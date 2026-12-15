package checkoutsessionuc

import (
	"context"
	"strings"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/canonicalizer/phonenumber/iran"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/canonicalizer/phonenumber"
	"github.com/parstis/bnpl-backend/pkg/core/checkouturl"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutorigin "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/checkoutorigin"
	otppolicy "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/otp"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	coresaga "github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/secretbox"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	otpusecase "github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

type newDeps struct {
	pool                       repo.Pool
	checkoutSession            repo.CheckoutSession
	merchantProfile            repo.MerchantProfile
	merchantOutlet             repo.MerchantOutlet
	customerProfile            repo.CustomerProfile
	creditAccount              repo.CreditAccount
	contract                   repo.Contract
	paymentAttempt             repo.PaymentAttempt
	installment                repo.Installment
	installmentCharge          repo.InstallmentCharge
	decisionRepo               repo.Decision
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation
	checkoutPolicies           *checkout.Registry
	managedRuntime             *policymanagementuc.Runtime
	decision                   *decisionuc.UseCase
	contractUC                 *contractuc.UseCase
	outbox                     repo.Outbox
	customerPhoneBox           secretbox.Box
	checkoutURLs               checkouturl.Builder
	ttl                        time.Duration
	expiryBatchSize            int
	otpHasher                  fingerprint.Hasher
	customerResolver           customer.Resolver
	notificationSubmitter      notification.Submitter
	jurisdictions              domaincapability.OriginationJurisdictions
	phoneCanonicalizer         phonenumber.Canonicalizer
	otpUC                      *otpusecase.UseCase
	otpTemplateID              string
}

func mustTestCheckoutURLs(t *testing.T) checkouturl.Builder {
	t.Helper()

	origin, err := checkoutorigin.Development([]string{"bnpl.example"}).Parse("https://bnpl.example")
	require.NoError(t, err)

	return checkouturl.New(origin)
}

func newTestSecretBox(t *testing.T) *mock.SecretBox {
	t.Helper()

	box := mock.NewSecretBox(t)
	box.EXPECT().
		Encrypt(testifymock.Anything).
		RunAndReturn(func(plaintext string) (string, string, error) {
			return "sb1." + plaintext, "test", nil
		}).
		Maybe()
	box.EXPECT().
		Decrypt(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ciphertext string, _ string) (string, error) {
			return strings.TrimPrefix(ciphertext, "sb1."), nil
		}).
		Maybe()

	return box
}

func newTestPhoneCanonicalizer(t *testing.T) *mock.PhoneCanonicalizer {
	t.Helper()

	c := mock.NewPhoneCanonicalizer(t)
	iranCanon := iran.New()
	c.EXPECT().
		Canonicalize(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(jurisdiction model.Jurisdiction, raw string) (string, error) {
			if jurisdiction != model.IRJurisdiction {
				return "", phonenumber.ErrUnsupportedJurisdiction
			}

			return iranCanon.Canonicalize(raw)
		}).
		Maybe()

	return c
}

func newTestDeps(t *testing.T) newDeps {
	t.Helper()

	checkoutPolicies, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	customerResolver := mock.NewCustomerResolver(t)
	customerResolver.EXPECT().
		ResolveByMobile(testifymock.Anything, testifymock.Anything).
		Maybe()

	notificationSubmitter := mock.NewNotificationSubmitter(t)
	notificationSubmitter.EXPECT().
		Submit(testifymock.Anything, testifymock.Anything).
		Maybe()

	jurisdictions, err := domaincapability.NewJurisdictions([]model.Jurisdiction{model.IRJurisdiction})
	require.NoError(t, err)

	pool := mock.NewPool(t)
	otpHasher := newTestOTPHasher(t)
	otpUC, err := otpusecase.New(
		pool,
		newFakeOTPRepo(),
		otpHasher,
		notificationSubmitter,
		otppolicy.V1(),
		adapterclock.NewFixed(time.Date(
			2026,
			time.August,
			9,
			12,
			0,
			0,
			0,
			time.UTC,
		), time.UTC),
		nil,
		newTestOTPObserver(t),
	)
	require.NoError(t, err)

	return newDeps{
		pool:                       pool,
		checkoutSession:            mock.NewCheckoutSession(t),
		merchantProfile:            mock.NewMerchantProfile(t),
		merchantOutlet:             mock.NewMerchantOutlet(t),
		customerProfile:            mock.NewCustomerProfile(t),
		contract:                   mock.NewContract(t),
		paymentAttempt:             mock.NewPaymentAttempt(t),
		installment:                mock.NewInstallment(t),
		installmentCharge:          mock.NewInstallmentCharge(t),
		decisionRepo:               mock.NewDecision(t),
		checkoutDecisionAllocation: mock.NewCheckoutDecisionAllocation(t),
		checkoutPolicies:           checkoutPolicies,
		managedRuntime:             managedpolicyfixture.NewRuntime(t, mock.NewClock(t)),
		decision:                   &decisionuc.UseCase{},
		contractUC:                 &contractuc.UseCase{},
		outbox:                     mock.NewOutbox(t),
		customerPhoneBox:           newTestSecretBox(t),
		checkoutURLs:               mustTestCheckoutURLs(t),
		ttl:                        30 * time.Minute,
		expiryBatchSize:            100,
		otpHasher:                  otpHasher,
		customerResolver:           customerResolver,
		notificationSubmitter:      notificationSubmitter,
		jurisdictions:              jurisdictions,
		phoneCanonicalizer:         newTestPhoneCanonicalizer(t),
		otpUC:                      otpUC,
		otpTemplateID:              testOTPTemplateID,
	}
}

func (d newDeps) newUseCase(t *testing.T) (*UseCase, error) {
	t.Helper()

	sagaRepo, sagaExec, sagaDef := mustStubConfirmationSaga(t, d)

	creditAccount := d.creditAccount
	if creditAccount == nil {
		creditAccount = mock.NewCreditAccount(t)
	}

	return New(
		d.pool,
		d.checkoutSession,
		d.merchantProfile,
		d.merchantOutlet,
		d.customerProfile,
		creditAccount,
		d.contract,
		d.paymentAttempt,
		d.installment,
		d.installmentCharge,
		d.decisionRepo,
		d.checkoutDecisionAllocation,
		d.checkoutPolicies,
		d.managedRuntime,
		d.decision,
		d.contractUC,
		d.outbox,
		mock.NewIdentifierGenerator(t),
		"bnpl.merchant.checkout.events.v1",
		d.customerPhoneBox,
		returndestination.Development(),
		mock.NewClock(t),
		d.checkoutURLs,
		d.ttl,
		d.expiryBatchSize,
		d.otpHasher,
		d.customerResolver, mock.NewCustomerSubjectResolver(t),
		d.jurisdictions,
		d.phoneCanonicalizer,
		d.otpUC,
		d.otpTemplateID,
		allowCheckoutReference{},
		merchantversions.New(),
		contractfixture.UnusedPaymentLinkAdmission(t, mock.NewClock(t)),
		sagaRepo,
		sagaExec,
		sagaDef,
		purchasegate.AllowAll{},
		newAllowAllCheckoutObserver(t),
	)
}

type stubSagaExecutor struct{}

func (stubSagaExecutor) ExecuteByID(context.Context, model.SagaID) error { return nil }

func mustStubConfirmationSaga(
	t *testing.T,
	d newDeps,
) (repo.Saga, coresaga.Executor, *ConfirmationSagaDefinition) {
	t.Helper()

	// Nil-dependency New() tests must reach New's own validation errors. Skip
	// building a real ConfirmationSagaDefinition when its inputs are absent.
	if d.pool == nil ||
		d.checkoutSession == nil ||
		d.merchantProfile == nil ||
		d.customerProfile == nil ||
		d.contract == nil ||
		d.paymentAttempt == nil ||
		d.outbox == nil {
		return mock.NewSaga(t), stubSagaExecutor{}, &ConfirmationSagaDefinition{}
	}

	lifecycle, err := NewLifecycleOutbox(
		d.merchantProfile,
		d.outbox,
		mock.NewIdentifierGenerator(t),
		"bnpl.merchant.checkout.events.v1",
	)
	require.NoError(t, err)

	clk := mock.NewClock(t)
	clk.EXPECT().Now().Return(time.Date(
		2026,
		1,
		1,
		0,
		0,
		0,
		0,
		time.UTC,
	)).Maybe()

	def, err := NewConfirmationSagaDefinition(
		d.pool,
		d.checkoutSession,
		d.customerProfile,
		d.contract,
		d.paymentAttempt,
		mock.NewSaga(t),
		&fakeContractCreator{},
		lifecycle,
		clk,
		time.Second,
		time.Minute,
		8,
		ConfirmationSagaHooks{},
	)
	require.NoError(t, err)

	return mock.NewSaga(t), stubSagaExecutor{}, def
}

func TestNew_ConstructsWithValidDependencies(t *testing.T) {
	t.Parallel()

	uc, err := newTestDeps(t).newUseCase(t)
	require.NoError(t, err)
	require.NotNil(t, uc)
}

func TestNew_RequiresValidManagedPolicyRuntime(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		runtime *policymanagementuc.Runtime
	}{
		{name: "missing"},
		{name: "uninitialized", runtime: &policymanagementuc.Runtime{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := newTestDeps(t)
			deps.managedRuntime = tc.runtime

			uc, err := deps.newUseCase(t)

			require.ErrorContains(t, err, "validate managed policy runtime")
			require.Nil(t, uc)
		})
	}
}

func TestNew_RequiresCheckoutURLBuilder(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.checkoutURLs = checkouturl.Builder{}

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresCheckoutSessionRepository(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.checkoutSession = nil

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresMerchantProfileRepository(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.merchantProfile = nil

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresMerchantOutletRepository(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.merchantOutlet = nil

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresCustomerProfileRepository(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.customerProfile = nil

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresContractUseCase(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.contractUC = nil

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresPositiveTTL(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.ttl = 0

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresPositiveExpiryBatchSize(t *testing.T) {
	t.Parallel()

	deps := newTestDeps(t)
	deps.expiryBatchSize = 0

	_, err := deps.newUseCase(t)
	require.Error(t, err)
}

func TestNew_RequiresOTPDependencies(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*newDeps){
		"otp hasher":              func(d *newDeps) { d.otpHasher = nil },
		"customer resolver":       func(d *newDeps) { d.customerResolver = nil },
		"jurisdiction capability": func(d *newDeps) { d.jurisdictions = nil },
		"phone canonicalizer":     func(d *newDeps) { d.phoneCanonicalizer = nil },
		"otp use case":            func(d *newDeps) { d.otpUC = nil },
		"otp template id":         func(d *newDeps) { d.otpTemplateID = "" },
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			deps := newTestDeps(t)
			mutate(&deps)

			_, err := deps.newUseCase(t)
			require.Error(t, err)
		})
	}
}

func TestHostedCheckoutURL_UsesConfiguredOrigin(t *testing.T) {
	t.Parallel()

	uc, err := newTestDeps(t).newUseCase(t)
	require.NoError(t, err)

	token := model.CheckoutSessionToken(
		"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	)
	require.Equal(
		t,
		"https://bnpl.example/checkout/"+token.String(),
		uc.hostedCheckoutURL(token),
	)
}
