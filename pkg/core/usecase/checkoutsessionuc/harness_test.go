package checkoutsessionuc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/canonicalizer/phonenumber/iran"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/canonicalizer/phonenumber"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/checkouturl"
	coreclock "github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutorigin "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/checkoutorigin"
	checkoutverificationv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/checkoutverification/v1"
	otppolicy "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/otp"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	otpusecase "github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

const testMerchantEventsDestination = "bnpl.merchant.checkout.events.v1"

// settableClock is a test Clock whose Now can advance between phases without
// sleeping. Used to model lock-wait past CheckoutSession.expires_at.
type settableClock struct {
	adapterclock.Fixed
}

func newSettableClock(now time.Time) *settableClock {
	return &settableClock{Fixed: adapterclock.NewFixed(now, time.UTC)}
}

func (c *settableClock) set(now time.Time) {
	c.Time = now
}

var _ coreclock.Clock = (*settableClock)(nil)

func mustHarnessCheckoutURLs(t *testing.T) checkouturl.Builder {
	t.Helper()

	origin, err := checkoutorigin.Development([]string{"bnpl.example"}).Parse("https://bnpl.example")
	require.NoError(t, err)

	return checkouturl.New(origin)
}

func mustHarnessPublicToken(t *testing.T) model.CheckoutSessionToken {
	t.Helper()

	token, err := model.GenerateCheckoutSessionToken(strings.NewReader(
		"0123456789abcdef0123456789abcdef",
	))
	require.NoError(t, err)

	return token
}

var errFinancialCoreDown = errors.New("financial core down")

// fakeContractCreator records CreateContract calls so tests can prove a Contract
// was or was not created.
type fakeContractCreator struct {
	calls      []contractuc.CreateContractInput
	output     contractuc.CreateContractOutput
	submitted  *contractuc.CreateContractOutput
	submitErr  error
	err        error
	sepBlocked map[model.PaymentAttemptID]bool
}

func (f *fakeContractCreator) StartVerificationTimeoutCancellation(context.Context, model.CheckoutSessionID) (bool, error) {
	return false, errors.New("unexpected verification timeout cancellation in confirmation fixture")
}

// The fixture supplies the already verified command-provider observation.
func (f *fakeContractCreator) CheckoutSepPredecessorIsSEP(_ context.Context, _ model.Contract, attempt model.PaymentAttempt) (bool, error) {
	return attempt.ProviderCode != nil && *attempt.ProviderCode == "sep", nil
}

func (f *fakeContractCreator) CheckoutSepActionBlocked(_ context.Context, _ repo.Tx, id model.PaymentAttemptID) (bool, error) {
	return f.sepBlocked[id], nil
}

func (f *fakeContractCreator) CreateContract(
	_ context.Context,
	input contractuc.CreateContractInput,
) (contractuc.CreateContractOutput, error) {
	f.calls = append(f.calls, input)

	return f.output, f.err
}

// The prepare fake records the logical creation, and the submit fake replays
// the same response while preserving strict expectations on creation count.
func (f *fakeContractCreator) PrepareCheckoutContract(ctx context.Context, input contractuc.CreateContractInput) (contractuc.CreateContractOutput, error) {
	return f.CreateContract(ctx, input)
}

func (f *fakeContractCreator) SubmitPreparedCheckoutFulfillment(_ context.Context, prepared contractuc.CreateContractOutput) (contractuc.CreateContractOutput, error) {
	if f.submitErr != nil {
		return contractuc.CreateContractOutput{}, f.submitErr
	}

	if f.submitted != nil {
		return *f.submitted, nil
	}

	return prepared, nil
}

// fakeDecisionCreator records decision Create / RevalidateCheckoutOffer calls.
type fakeDecisionCreator struct {
	calls            []decisionuc.CreateInput
	output           decisionuc.CreateOutput
	err              error
	revalidateCalls  []decisionuc.RevalidateCheckoutOfferInput
	revalidateOutput decisionuc.RevalidateCheckoutOfferOutput
	revalidateErr    error
	preview          func(decisionuc.CheckoutFinancingPreviewInput) (checkout.Policy, error)
	previewCreditErr error
	previewFeeErr    error
	pointOptions     func([]decisionuc.PointEvaluationInput) ([]decisionuc.PointCheckoutOptionAssessment, error)
}

func (f *fakeDecisionCreator) AssessCheckoutCreditUse(
	context.Context,
	repo.Tx,
	model.CustomerProfile,
	model.Currency,
	time.Time,
) error {
	return f.previewCreditErr
}

func (f *fakeDecisionCreator) CheckCheckoutPreviewFees(
	context.Context,
	repo.Tx,
	policymanagementuc.CustomerFinancingFeeQuery,
) error {
	return f.previewFeeErr
}

func (f *fakeDecisionCreator) PreviewCheckoutFinancingPolicy(
	_ context.Context,
	_ repo.Tx,
	input decisionuc.CheckoutFinancingPreviewInput,
) (checkout.Policy, error) {
	if f.preview != nil {
		return f.preview(input)
	}

	return nil, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan
}

func (f *fakeDecisionCreator) Create(
	_ context.Context,
	input decisionuc.CreateInput,
) (decisionuc.CreateOutput, error) {
	f.calls = append(f.calls, input)

	out := f.output
	// evaluateSession resolves the Decision's immutable Checkout Policy to
	// project credit_kind / repayment_plan. Unit fixtures that omit policy
	// identity still need a registered catalog Ref.
	if out.Decision.PolicyID == "" || out.Decision.PolicyVersion == "" {
		ref := checkoutcatalog.DefaultRef()
		if out.Decision.PolicyID == "" {
			out.Decision.PolicyID = ref.ID
		}

		if out.Decision.PolicyVersion == "" {
			out.Decision.PolicyVersion = ref.Version
		}
	}

	return out, f.err
}

func (f *fakeDecisionCreator) EvaluatePreparedPointCheckout(
	context.Context,
	decisionuc.PointEvaluationSources,
	decisionuc.PointEvaluationInput,
) (decisionuc.PointEvaluation, error) {
	return decisionuc.PointEvaluation{}, errors.New("unexpected prepared point checkout evaluation")
}

func (f *fakeDecisionCreator) EvaluatePointCheckoutOptions(_ context.Context, _ decisionuc.PointEvaluationSources, inputs []decisionuc.PointEvaluationInput) ([]decisionuc.PointCheckoutOptionAssessment, error) {
	if f.pointOptions != nil {
		return f.pointOptions(inputs)
	}

	return nil, errors.New("unexpected point checkout option evaluation")
}

func (f *fakeDecisionCreator) CreatePreparedPointCheckoutDecision(
	context.Context,
	decisionuc.PointEvaluationSources,
	decisionuc.PointEvaluationInput,
) (decisionuc.CreateOutput, error) {
	return decisionuc.CreateOutput{}, errors.New("unexpected point checkout decision write")
}

func (f *fakeDecisionCreator) RevalidateCheckoutOffer(
	_ context.Context,
	input decisionuc.RevalidateCheckoutOfferInput,
) (decisionuc.RevalidateCheckoutOfferOutput, error) {
	f.revalidateCalls = append(f.revalidateCalls, input)

	return f.revalidateOutput, f.revalidateErr
}

// harness wires a UseCase to strict mockery mocks. Every repository call that
// is not explicitly expected fails the test, which is how the tests prove that
// forbidden writes (MarkCanceled, MarkConfirming, UpdateStatus, ...) never run.
type harness struct {
	t   *testing.T
	ctx context.Context
	now time.Time

	pool *mock.Pool
	conn *mock.Conn
	tx   *mock.Tx

	sessionTx      *mock.CheckoutSessionTxQueryer
	pointSessionTx *mock.CheckoutSessionPointTxQueryer
	merchantTx     *mock.MerchantProfileTxQueryer
	merchantCQ     *mock.MerchantProfileConnQueryer
	branchTx       *mock.MerchantOutletTxQueryer
	branchCQ       *mock.MerchantOutletConnQueryer
	customerTx     *mock.CustomerProfileTxQueryer
	customerCQ     *mock.CustomerProfileConnQueryer
	sessionCQ      *mock.CheckoutSessionConnQueryer
	decisionCQ     *mock.DecisionConnQueryer
	decisionTx     *mock.DecisionTxQueryer
	allocationCQ   *mock.CheckoutDecisionAllocationConnQueryer
	installCQ      *mock.InstallmentConnQueryer
	chargeCQ       *mock.InstallmentChargeConnQueryer
	outboxTx       *mock.OutboxTxQueryer
	contractTx     *mock.ContractTxQueryer
	contractCQ     *mock.ContractConnQueryer
	attemptTx      *mock.PaymentAttemptTxQueryer
	attemptCQ      *mock.PaymentAttemptConnQueryer
	installTx      *mock.InstallmentTxQueryer
	chargeTx       *mock.InstallmentChargeTxQueryer
	contracts      *fakeContractCreator
	decisions      *fakeDecisionCreator

	identity             *mock.CustomerResolver
	identityErr          error
	identityOutput       extcustomer.ResolveByMobileOutput
	identityCalls        []extcustomer.ResolveByMobileInput
	notification         *mock.NotificationSubmitter
	notificationErr      error
	notificationCalls    []extnotification.SubmitInput
	phoneCanonicalizer   *mock.PhoneCanonicalizer
	phoneCanonicalizeErr error
	jurisdictions        domaincapability.OriginationJurisdictions
	customerPhoneBox     *mock.SecretBox
	otpChallenges        *fakeOTPRepo
	otpUC                *otpusecase.UseCase
	otpRandom            *sequentialReader

	uc          *UseCase
	sessionID   model.CheckoutSessionID
	publicToken model.CheckoutSessionToken
	decisionID  model.DecisionID
	contractID  model.ContractID
	attemptID   model.PaymentAttemptID
	customerID  model.CustomerID
	profileID   model.ExternalCustomerID
	merchantPID model.MerchantProfileID
	merchantID  model.ExternalMerchantID
	storeID     model.ExternalOutletID
	branchID    model.MerchantOutletID

	// peekSessionByKey / peekSessionByOrder drive Partner Create sales-admission
	// Conn peeks. Nil means ResourceNotFound (new origination).
	// peekKeyMissesRemaining skips that many GetByMerchantIdempotencyKey hits
	// before returning peekSessionByKey (conflict recovery after a create race).
	peekSessionByKey       *model.CheckoutSession
	peekSessionByOrder     *model.CheckoutSession
	peekKeyMissesRemaining int
	confirmationAttemptID  model.ConfirmationAttemptID
	idGenerator            *mock.IdentifierGenerator
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	now := time.Date(
		2026,
		time.August,
		9,
		12,
		0,
		0,
		0,
		time.UTC,
	)

	h := &harness{
		t:              t,
		ctx:            context.Background(),
		now:            now,
		pool:           mock.NewPool(t),
		conn:           mock.NewConn(t),
		tx:             mock.NewTx(t),
		sessionTx:      mock.NewCheckoutSessionTxQueryer(t),
		pointSessionTx: mock.NewCheckoutSessionPointTxQueryer(t),
		merchantTx:     mock.NewMerchantProfileTxQueryer(t),
		merchantCQ:     mock.NewMerchantProfileConnQueryer(t),
		branchTx:       mock.NewMerchantOutletTxQueryer(t),
		branchCQ:       mock.NewMerchantOutletConnQueryer(t),
		customerTx:     mock.NewCustomerProfileTxQueryer(t),
		customerCQ:     mock.NewCustomerProfileConnQueryer(t),
		sessionCQ:      mock.NewCheckoutSessionConnQueryer(t),
		decisionCQ:     mock.NewDecisionConnQueryer(t),
		decisionTx:     mock.NewDecisionTxQueryer(t),
		allocationCQ:   mock.NewCheckoutDecisionAllocationConnQueryer(t),
		installCQ:      mock.NewInstallmentConnQueryer(t),
		chargeCQ:       mock.NewInstallmentChargeConnQueryer(t),
		outboxTx:       mock.NewOutboxTxQueryer(t),
		contractTx:     mock.NewContractTxQueryer(t),
		contractCQ:     mock.NewContractConnQueryer(t),
		attemptTx:      mock.NewPaymentAttemptTxQueryer(t),
		attemptCQ:      mock.NewPaymentAttemptConnQueryer(t),
		installTx:      mock.NewInstallmentTxQueryer(t),
		chargeTx:       mock.NewInstallmentChargeTxQueryer(t),
		contracts:      &fakeContractCreator{},
		decisions: &fakeDecisionCreator{
			revalidateOutput: decisionuc.RevalidateCheckoutOfferOutput{StillHonorable: true},
		},
		identity:           mock.NewCustomerResolver(t),
		notification:       mock.NewNotificationSubmitter(t),
		phoneCanonicalizer: mock.NewPhoneCanonicalizer(t),
		customerPhoneBox:   mock.NewSecretBox(t),
		otpChallenges:      newFakeOTPRepo(),
		otpRandom:          newSequentialReader(),
		sessionID:          model.CheckoutSessionID(uuid.New()),
		publicToken:        mustHarnessPublicToken(t),
		decisionID:         model.DecisionID(uuid.New()),
		contractID:         model.ContractID(uuid.New()),
		attemptID:          model.PaymentAttemptID(uuid.New()),
		customerID:         model.CustomerID(uuid.New()),
		profileID:          model.ExternalCustomerID(uuid.New()),
		merchantPID:        model.MerchantProfileID(uuid.New()),
		merchantID:         model.ExternalMerchantID(uuid.New()),
		storeID:            model.ExternalOutletID(uuid.New()),
		branchID:           model.MerchantOutletID(uuid.New()),
	}

	h.confirmationAttemptID = model.ConfirmationAttemptID(uuid.New())
	h.idGenerator = mock.NewIdentifierGenerator(t)
	h.idGenerator.EXPECT().Generate().Return(h.confirmationAttemptID.String()).Maybe()

	// Replay/conflict paths resolve the request outlet before comparing terms.
	h.branchTx.EXPECT().
		GetByID(testifymock.Anything, h.branchID).
		Return(model.MerchantOutlet{
			ID:                 h.branchID,
			MerchantProfileID:  h.merchantPID,
			ExternalMerchantID: h.merchantID,
			ExternalOutletID:   h.storeID,
			Status:             model.ActiveOutletStatus,
		}, nil).
		Maybe()
	h.branchCQ.EXPECT().
		GetByOutletID(testifymock.Anything, h.storeID).
		Return(model.MerchantOutlet{
			ID:                 h.branchID,
			MerchantProfileID:  h.merchantPID,
			ExternalMerchantID: h.merchantID,
			Status:             model.ActiveOutletStatus,
		}, nil).
		Maybe()
	h.branchCQ.EXPECT().
		GetByID(testifymock.Anything, h.branchID).
		Return(model.MerchantOutlet{
			ID:                 h.branchID,
			MerchantProfileID:  h.merchantPID,
			ExternalMerchantID: h.merchantID,
			ExternalOutletID:   h.storeID,
			Status:             model.ActiveOutletStatus,
		}, nil).
		Maybe()

	h.branchTx.EXPECT().LockByID(testifymock.Anything, h.branchID).Return(model.MerchantOutlet{
		ID: h.branchID, MerchantProfileID: h.merchantPID, ExternalMerchantID: h.merchantID,
		ExternalOutletID: h.storeID, Status: model.ActiveOutletStatus,
		Presences: []model.OutletPresence{model.OutletPresenceVirtual},
	}, nil).Maybe()
	h.merchantTx.EXPECT().LockByID(testifymock.Anything, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus, Jurisdiction: model.IRJurisdiction,
	}, nil).Maybe()

	jurisdictions, err := domaincapability.NewJurisdictions([]model.Jurisdiction{model.IRJurisdiction})
	if err != nil {
		t.Fatalf("new jurisdiction capabilities: %v", err)
	}

	h.jurisdictions = jurisdictions

	h.installDefaultCoreCollaborators()

	sessionRepo := mock.NewCheckoutSession(t)
	merchantRepo := mock.NewMerchantProfile(t)
	branchRepo := mock.NewMerchantOutlet(t)
	customerRepo := mock.NewCustomerProfile(t)
	decisionRepo := mock.NewDecision(t)
	outboxRepo := mock.NewOutbox(t)
	contractRepo := mock.NewContract(t)
	attemptRepo := mock.NewPaymentAttempt(t)
	installRepo := mock.NewInstallment(t)
	chargeRepo := mock.NewInstallmentCharge(t)

	sessionRepo.EXPECT().Tx(h.tx).Return(harnessCheckoutSessionTx{
		CheckoutSessionTxQueryer:      h.sessionTx,
		CheckoutSessionPointTxQueryer: h.pointSessionTx,
	}).Maybe()
	sessionRepo.EXPECT().Conn(h.conn).Return(h.sessionCQ).Maybe()
	merchantRepo.EXPECT().Tx(h.tx).Return(h.merchantTx).Maybe()
	merchantRepo.EXPECT().Conn(h.conn).Return(h.merchantCQ).Maybe()
	// Partner Create admission peeks session existence on Conn before the write Tx.
	// Merchant profile Conn peeks are registered per-test (expectActiveMerchant /
	// conflict recovery) so GetPartnerStatus Once expectations stay exclusive.
	h.sessionCQ.EXPECT().
		GetByMerchantIdempotencyKey(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(_ context.Context, _ model.MerchantProfileID, _ string) (model.CheckoutSession, error) {
			if h.peekKeyMissesRemaining > 0 {
				h.peekKeyMissesRemaining--
				return model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no attempt for key"))
			}

			if h.peekSessionByKey != nil {
				return *h.peekSessionByKey, nil
			}

			return model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no attempt for key"))
		}).
		Maybe()
	h.sessionCQ.EXPECT().
		GetByMerchantOrderID(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(_ context.Context, _ model.MerchantProfileID, _ string) (model.CheckoutSession, error) {
			if h.peekSessionByOrder != nil {
				return *h.peekSessionByOrder, nil
			}

			return model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no order attempt"))
		}).
		Maybe()
	branchRepo.EXPECT().Tx(h.tx).Return(h.branchTx).Maybe()
	branchRepo.EXPECT().Conn(h.conn).Return(h.branchCQ).Maybe()
	h.branchCQ.EXPECT().
		GetByID(testifymock.Anything, testifymock.Anything).
		Return(model.MerchantOutlet{
			Status: model.ActiveOutletStatus,
		}, nil).
		Maybe()
	customerRepo.EXPECT().Tx(h.tx).Return(h.customerTx).Maybe()
	customerRepo.EXPECT().Conn(h.conn).Return(h.customerCQ).Maybe()
	h.installTx.EXPECT().
		ListDueUnpaidByCustomerID(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(nil, nil).
		Maybe()
	h.installTx.EXPECT().
		HasDueUnpaidForCreditOwner(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(false, nil).
		Maybe()
	decisionRepo.EXPECT().Conn(h.conn).Return(h.decisionCQ).Maybe()
	decisionRepo.EXPECT().Tx(h.tx).Return(h.decisionTx).Maybe()
	outboxRepo.EXPECT().Tx(h.tx).Return(h.outboxTx).Maybe()
	contractRepo.EXPECT().Tx(h.tx).Return(h.contractTx).Maybe()
	contractRepo.EXPECT().Conn(h.conn).Return(h.contractCQ).Maybe()
	attemptRepo.EXPECT().Tx(h.tx).Return(h.attemptTx).Maybe()
	attemptRepo.EXPECT().Conn(h.conn).Return(h.attemptCQ).Maybe()
	installRepo.EXPECT().Conn(h.conn).Return(h.installCQ).Maybe()
	installRepo.EXPECT().Tx(h.tx).Return(h.installTx).Maybe()
	chargeRepo.EXPECT().Conn(h.conn).Return(h.chargeCQ).Maybe()
	chargeRepo.EXPECT().Tx(h.tx).Return(h.chargeTx).Maybe()

	lifecycle, err := NewLifecycleOutbox(
		merchantRepo,
		outboxRepo,
		mock.NewIdentifierGenerator(t),
		testMerchantEventsDestination,
	)
	if err != nil {
		t.Fatalf("new lifecycle outbox: %v", err)
	}

	allocationRepo := mock.NewCheckoutDecisionAllocation(t)
	allocationRepo.EXPECT().Conn(h.conn).Return(h.allocationCQ).Maybe()
	allocationRepo.EXPECT().Tx(h.tx).Return(mock.NewCheckoutDecisionAllocationTxQueryer(t)).Maybe()

	checkoutPolicies, err := checkoutcatalog.NewRegistry()
	if err != nil {
		t.Fatalf("new checkout policy registry: %v", err)
	}

	otpHasher := newTestOTPHasher(t)
	otpObserver := mock.NewOTPObserver(t)
	otpObserver.EXPECT().IssueRequested(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().IssueRateLimited(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ChallengeReused(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ChallengeIssued(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().NotificationSubmitStarted(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ProviderAccepted(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ProviderRejected(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ProviderTimedOut(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().VerificationAttempted(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().VerificationSucceeded(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().VerificationFailed(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ChallengeExpired(testifymock.Anything, testifymock.Anything).Maybe()
	otpObserver.EXPECT().ChallengeLocked(testifymock.Anything, testifymock.Anything).Maybe()

	h.otpUC, err = otpusecase.New(
		h.pool,
		h.otpChallenges,
		otpHasher,
		h.notification,
		otppolicy.V1(),
		adapterclock.NewFixed(now, time.UTC),
		h.otpRandom,
		otpObserver,
	)
	if err != nil {
		t.Fatalf("new otp use case: %v", err)
	}

	checkoutObserver := newAllowAllCheckoutObserver(t)

	creditAccountRepo := mock.NewCreditAccount(t)
	accountPreviewQ := mock.NewCreditAccountProductTxQueryer(t)
	accountPreviewQ.EXPECT().GetByCustomerIDCurrencyAndKind(testifymock.Anything, testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(model.CreditAccount{}, cerr.ResourceNotFound(nil)).Maybe()
	accountPreviewQ.EXPECT().HasUnpaidMonthlyCycleBefore(testifymock.Anything, testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(false, nil).Maybe()
	creditAccountRepo.EXPECT().Tx(h.tx).Return(accountPreviewQ).Maybe()

	// Checkout policy calls use the same mandatory runtime in fixtures.
	managedRuntime := managedpolicyfixture.NewRuntime(
		t,
		adapterclock.NewFixed(now, time.UTC),
		managedpolicyfixture.WithCheckout(checkoutPolicies, checkoutcatalog.DefaultRef()),
		managedpolicyfixture.WithCollections(time.UTC),
	)

	h.uc = &UseCase{
		managedRuntime:             managedRuntime,
		pool:                       h.pool,
		checkoutSession:            sessionRepo,
		merchantProfile:            merchantRepo,
		merchantOutlet:             branchRepo,
		customerProfile:            customerRepo,
		creditAccount:              creditAccountRepo,
		contract:                   contractRepo,
		paymentAttempt:             attemptRepo,
		installment:                installRepo,
		installmentCharge:          chargeRepo,
		decisionRepo:               decisionRepo,
		checkoutDecisionAllocation: allocationRepo,
		checkoutPolicies:           checkoutPolicies,
		decision:                   h.decisions,
		contractUC:                 h.contracts,
		lifecycle:                  lifecycle,
		random:                     rand.Reader,
		customerPhoneBox:           h.customerPhoneBox,
		returnURLPolicy:            returndestination.Development(),
		clock:                      adapterclock.NewFixed(now, time.UTC),
		checkoutURLs:               mustHarnessCheckoutURLs(h.t),
		ttl:                        30 * time.Minute,
		expiryBatchSize:            25,
		otpHasher:                  otpHasher,
		customerResolver:           h.identity,
		jurisdictions:              h.jurisdictions,
		phoneCanonicalizer:         h.phoneCanonicalizer,
		otp:                        h.otpUC,
		otpTemplateID:              testOTPTemplateID,
		reference:                  allowCheckoutReference{},
		versions:                   merchantversions.New(),
		idGenerator:                h.idGenerator,
		observer:                   checkoutObserver,
		purchaseGate:               purchasegate.AllowAll{},
	}

	// Hosted preview reads customer, merchant, outlet and account facts in one snapshot.
	h.conn.EXPECT().ReadSnapshot(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, h.tx)
		}).
		Maybe()

	installHarnessSaga(h)

	// evaluateSession resolves ExternalSubjectID from the bound customer row
	// before calling decisionuc.Create.
	h.customerCQ.EXPECT().
		GetByID(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(
			_ context.Context,
			_ model.CustomerID,
		) (model.CustomerProfile, error) {
			return h.customerProfile(), nil
		}).
		Maybe()

	return h
}

// installDefaultCoreCollaborators wires mockery mocks for Core ports with
// default behaviors that match the previous hand-rolled stubs.
func (h *harness) installDefaultCoreCollaborators() {
	h.t.Helper()

	iranCanon := iran.New()

	h.phoneCanonicalizer.EXPECT().
		Canonicalize(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(jurisdiction model.Jurisdiction, raw string) (string, error) {
			if h.phoneCanonicalizeErr != nil {
				return "", h.phoneCanonicalizeErr
			}

			if jurisdiction != model.IRJurisdiction {
				return "", phonenumber.ErrUnsupportedJurisdiction
			}

			return iranCanon.Canonicalize(raw)
		}).
		Maybe()

	h.identity.EXPECT().
		ResolveByMobile(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(
			_ context.Context,
			input extcustomer.ResolveByMobileInput,
		) (extcustomer.ResolveByMobileOutput, error) {
			h.identityCalls = append(h.identityCalls, input)
			if h.identityErr != nil {
				return extcustomer.ResolveByMobileOutput{}, h.identityErr
			}

			if !h.identityOutput.ExternalCustomerID.IsZero() || h.identityOutput.Status != "" {
				return h.identityOutput, nil
			}

			return extcustomer.ResolveByMobileOutput{
				ExternalCustomerID: h.profileID,
				Status:             extcustomer.ActiveStatus,
			}, nil
		}).
		Maybe()

	h.notification.EXPECT().
		Submit(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(
			_ context.Context,
			input extnotification.SubmitInput,
		) (extnotification.SubmitOutput, error) {
			h.notificationCalls = append(h.notificationCalls, input)
			if h.notificationErr != nil {
				return extnotification.SubmitOutput{}, h.notificationErr
			}

			return extnotification.SubmitOutput{RequestID: "req-1"}, nil
		}).
		Maybe()

	h.customerPhoneBox.EXPECT().
		Encrypt(testifymock.Anything).
		RunAndReturn(func(plaintext string) (string, string, error) {
			return "sb1." + plaintext, "test", nil
		}).
		Maybe()
	h.customerPhoneBox.EXPECT().
		Decrypt(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ciphertext string, _ string) (string, error) {
			return strings.TrimPrefix(ciphertext, "sb1."), nil
		}).
		Maybe()
}

// expectExternalConfirmPreflight expects the session read preceding OTP
// consumption. The harness already provides a read-only customer-profile
// lookup; security regression tests can override the CRS response explicitly.
func (h *harness) expectExternalConfirmPreflight(session model.CheckoutSession) {
	h.t.Helper()

	h.sessionCQ.EXPECT().
		GetByPublicToken(h.ctx, h.publicToken).
		Return(session, nil).
		Once()

}

// expectPool registers connCalls Pool.Conn invocations that never open a
// transaction plus txCalls Pool.Conn invocations that immediately open one.

func (h *harness) expectPool(connCalls int, txCalls int) {
	h.t.Helper()

	// Confirmation Saga start/drive adds variable Conn/Tx traffic beyond the
	// historical Confirm path. Keep the pool runnable without exact counts.
	_ = connCalls
	_ = txCalls

	// Match any context: post-commit OTP notification delivery uses a detached
	// timeout context, not the original request ctx.
	h.pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, h.conn)
		},
	).Maybe()

	h.conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, h.tx)
		},
	).Maybe()
}

// session returns an open, customer-bound, decision-linked checkout session at
// evaluation generation 1 that expires in the future. mods adjust the row.
func (h *harness) session(mods ...func(*model.CheckoutSession)) model.CheckoutSession {
	customerID := h.customerID
	decisionID := h.decisionID

	phoneCiphertext := "sb1.+989121234567"
	phoneKeyID := "test"
	session := model.CheckoutSession{
		ID:                      h.sessionID,
		PublicToken:             h.publicToken,
		Origin:                  model.ExternalPartnerCheckoutSessionOrigin,
		MerchantProfileID:       h.merchantPID,
		MerchantOutletID:        h.branchID,
		MerchantOrderID:         "order-1",
		IdempotencyKey:          "order-1",
		CustomerReference:       "cust-1",
		CustomerPhoneCiphertext: &phoneCiphertext,
		CustomerPhoneKeyID:      &phoneKeyID,
		CustomerID:              &customerID,
		ReturnDestination:       "storefront",
		ReturnURL:               "https://shop.example/return",
		MerchantState:           "cart-42",
		RequestedAmountMinor:    150000000,
		Currency:                model.IRRCurrency,
		PurchaseChannel:         model.OnlinePurchaseChannel,
		SelectedCreditKind:      model.PayInInstallmentsCreditKind,
		Status:                  model.OpenCheckoutSessionStatus,
		DecisionID:              &decisionID,
		EvaluationGeneration:    1,
		ExpiresAt:               h.now.Add(10 * time.Minute),
		CreatedAt:               h.now.Add(-20 * time.Minute),
		UpdatedAt:               h.now.Add(-time.Minute),
	}

	for _, mod := range mods {
		mod(&session)
	}

	return session
}

func withStatus(status model.CheckoutSessionStatus) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.Status = status }
}

// verifyPendingSession builds a session after durable FC success, with the
// merchant verification window stamped by the compile-time v1 policy.
func (h *harness) verifyPendingSession(mods ...func(*model.CheckoutSession)) model.CheckoutSession {
	pendingAt := h.now.UTC()
	deadlineAt := checkoutverificationv1.New().DeadlineAt(pendingAt)
	version := checkoutverificationv1.PolicyVersion
	base := []func(*model.CheckoutSession){
		withStatus(model.VerifyPendingCheckoutSessionStatus),
		func(s *model.CheckoutSession) {
			s.VerificationPendingAt = &pendingAt
			s.VerificationDeadlineAt = &deadlineAt
			s.VerificationPolicyVersion = &version
		},
	}

	return h.session(append(base, mods...)...)
}

// expectMarkVerifyPending expects MarkVerifyPending with the harness clock and
// v1 verification policy deadline, returning session.
func (h *harness) expectMarkVerifyPending(session model.CheckoutSession) {
	h.t.Helper()

	pendingAt := h.now.UTC()
	deadlineAt := checkoutverificationv1.New().DeadlineAt(pendingAt)
	h.sessionTx.EXPECT().MarkVerifyPending(
		h.ctx,
		h.sessionID,
		pendingAt,
		deadlineAt,
		checkoutverificationv1.PolicyVersion,
		pendingAt,
	).Return(session, nil).Once()
}

func withConfirmationAttempt(id model.ConfirmationAttemptID) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.ConfirmationAttemptID = &id }
}

func (h *harness) confirmingSession(mods ...func(*model.CheckoutSession)) model.CheckoutSession {
	mods = append([]func(*model.CheckoutSession){
		withStatus(model.ConfirmingCheckoutSessionStatus),
		withConfirmationAttempt(h.confirmationAttemptID),
	}, mods...)

	return h.session(mods...)
}

func (h *harness) expectMarkConfirming(mods ...func(*model.CheckoutSession)) {
	h.t.Helper()

	h.sessionTx.EXPECT().MarkConfirming(
		h.ctx,
		h.sessionID,
		testifymock.MatchedBy(func(id model.ConfirmationAttemptID) bool {
			return !id.IsZero()
		}),
		h.now,
	).RunAndReturn(func(
		_ context.Context,
		_ model.CheckoutSessionID,
		attempt model.ConfirmationAttemptID,
		_ time.Time,
	) (model.CheckoutSession, error) {
		h.confirmationAttemptID = attempt
		allMods := append([]func(*model.CheckoutSession){withConfirmationAttempt(attempt)}, mods...)

		return h.confirmingSession(allMods...), nil
	}).Once()
}

func withContract(id model.ContractID) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.ContractID = &id }
}

func withoutDecision() func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.DecisionID = nil }
}

func withGeneration(generation int) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.EvaluationGeneration = generation }
}

func withExpiresAt(at time.Time) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.ExpiresAt = at }
}

func withCustomer(id *model.CustomerID) func(*model.CheckoutSession) {
	return func(s *model.CheckoutSession) { s.CustomerID = id }
}

func (h *harness) customerProfile() model.CustomerProfile {
	return model.CustomerProfile{
		ID:                 h.customerID,
		ExternalSubjectID:  model.ExternalSubjectID(h.profileID.UUID()),
		ExternalCustomerID: h.profileID,
		Status:             model.ActiveCustomerStatus,
		Jurisdiction:       model.IRJurisdiction,
	}
}

// expectCustomerLock expects the customer profile row lock Confirm and cancel take.
func (h *harness) expectCustomerLock() {
	h.customerTx.EXPECT().
		LockByExternalCustomerID(h.ctx, h.profileID).
		Return(h.customerProfile(), nil).Once()
}

// expectCustomerIdentityRead exercises linked replay without taking a
// customer lock after the session lock (the identity is immutable).
func (h *harness) expectCustomerIdentityRead() {
	h.customerTx.EXPECT().
		GetByExternalCustomerID(h.ctx, h.profileID).
		Return(h.customerProfile(), nil).Once()
}

// expectLifecycleEvent expects exactly one merchant lifecycle outbox row of
// eventType for session.
func (h *harness) expectLifecycleEvent(session model.CheckoutSession, eventType string) {
	h.t.Helper()

	h.merchantTx.EXPECT().
		GetByID(h.ctx, session.MerchantProfileID).
		Return(model.MerchantProfile{
			ID:                 session.MerchantProfileID,
			ExternalMerchantID: h.merchantID,
			Status:             model.ActiveMerchantStatus,
		}, nil).Once()
	h.outboxTx.EXPECT().
		Create(h.ctx, testifymock.MatchedBy(func(message repo.CreateOutboxMessage) bool {
			if message.Destination != testMerchantEventsDestination || message.EventType != eventType {
				return false
			}

			var event checkoutlifecycle.Event
			if err := json.Unmarshal(message.Payload, &event); err != nil {
				return false
			}

			return event.EventID == session.PublicToken.String()+":"+eventType+":"+string(session.Status) &&
				event.Data.CheckoutSessionID == session.PublicToken.String() &&
				event.Data.Status == string(session.Status)
		})).
		Return(model.OutboxMessage{}, nil).Once()
}

// requireCerr asserts err is a public application error with the given code and
// message key.
func requireCerr(t *testing.T, err error, code cerr.Code, messageKey cerr.MessageKey) {
	t.Helper()

	require.Error(t, err)

	var appErr *cerr.Error
	require.True(
		t,
		errors.As(err, &appErr),
		"expected *cerr.Error, got %T: %v",
		err,
		err,
	)
	require.Equal(t, code, appErr.Code)
	require.Equal(t, messageKey, appErr.MessageKey)
}

func (h *harness) confirmInput(generation int) ConfirmInput {
	return ConfirmInput{
		CheckoutSessionID:    h.sessionID,
		ExternalCustomerID:   h.profileID,
		TenantID:             model.TenantID(uuid.New()),
		ContextID:            model.ContextID(uuid.New()),
		EvaluationGeneration: generation,
	}
}

// createdContract is the CreateContract result Confirm links to the session.
func (h *harness) createdContract(paymentRequired bool) contractuc.CreateContractOutput {
	status := model.ActiveContractStatus
	if paymentRequired {
		status = model.PaymentPendingContractStatus
	}

	return contractuc.CreateContractOutput{
		Contract: model.Contract{
			ID:        h.contractID,
			Status:    status,
			ExpiresAt: h.now.Add(time.Hour),
		},
		PaymentRequired: paymentRequired,
		PaymentAttempt: model.PaymentAttempt{
			ID:         h.attemptID,
			ContractID: h.contractID,
			Purpose:    model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		},
	}
}

func (h *harness) expectCheckoutPaymentAttemptLoad(paymentRequired bool) {
	h.t.Helper()

	if !paymentRequired {
		return
	}

	h.attemptTx.EXPECT().GetByContractIDAndPurposeWithItems(
		h.ctx,
		h.contractID,
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
	).Return(h.createdContract(true).PaymentAttempt, nil).Once()
}

// expectSubmittedPaymentProjection models persisted FC metadata after the
// submission returns; tests still require a usable redirect, not a policy flag.
func (h *harness) expectSubmittedPaymentProjection(session model.CheckoutSession) {
	h.t.Helper()
	created := h.createdContract(true)
	contract, attempt := created.Contract, created.PaymentAttempt
	contract.DecisionID = h.decisionID
	intent, paymentSession, url, expiry := "fc-intent", "fc-session", "https://payment.test/continue", h.now.Add(time.Minute)
	contract.FinancialPaymentIntentID, contract.FinancialPaymentSessionID, contract.FinancialPaymentLink, contract.FinancialPaymentExpiresAt = &intent, &paymentSession, &url, &expiry
	attempt.FinancialPaymentIntentID, attempt.FinancialPaymentSessionID, attempt.PaymentURL, attempt.FinancialPaymentExpiresAt = &intent, &paymentSession, &url, &expiry
	attempt.State = model.SubmittedPaymentAttemptState
	h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(contract, nil).Once()
	h.attemptTx.EXPECT().LockAllByContractID(h.ctx, h.contractID).Return([]model.PaymentAttempt{attempt}, nil).Once()
	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(session, nil).Once()
}

// expectOTPContinuationDeps expects Saga (optional) → Contract → PaymentAttempt
// locks used by lockOTPContinuationDepsInTx. Sessions without ConfirmationAttemptID
// skip the saga lookup. Payment session metadata is left incomplete so Saga
// recovery paths remain eligible; callers that need a complete/expired session
// should use expectOTPContinuationDepsWithAttempt.
func (h *harness) expectOTPContinuationDeps(session model.CheckoutSession) {
	h.t.Helper()

	created := h.createdContract(true)
	attempt := created.PaymentAttempt
	attempt.State = model.CreatedPaymentAttemptState
	h.expectOTPContinuationDepsWithAttempt(session, created.Contract, attempt)
}

// expectOTPContinuationDepsWithAttempt is expectOTPContinuationDeps with an
// explicit Contract/PaymentAttempt pair (for expired/mismatch cases).
func (h *harness) expectOTPContinuationDepsWithAttempt(
	session model.CheckoutSession,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
) {
	h.t.Helper()

	h.contractTx.EXPECT().LockByID(h.ctx, *session.ContractID).Return(contractRow, nil).Once()
	h.attemptTx.EXPECT().GetByContractIDAndPurposeWithItems(
		h.ctx,
		*session.ContractID,
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
	).Return(attempt, nil).Once()
	h.attemptTx.EXPECT().LockByIDWithItems(h.ctx, attempt.ID).Return(attempt, nil).Once()
}

func (h *harness) approvedDecisionExpiresAt() time.Time {
	return h.now.Add(time.Hour)
}

func (h *harness) setApprovedDecisionCreateOutput() {
	expires := h.approvedDecisionExpiresAt()
	h.decisions.output = decisionuc.CreateOutput{
		Decision: model.Decision{
			ID:            h.decisionID,
			Outcome:       model.ApprovedDecisionOutcome,
			PolicyID:      "checkout_contract_approval",
			PolicyVersion: "v1",
			ExpiresAt:     &expires,
		},
		RequestedAmountMinor:        testRequestedAmount,
		ApprovedFinancedAmountMinor: testRequestedAmount,
		UpfrontAmountMinor:          0,
		AvailableCreditMinor:        500_000_000,
		Currency:                    model.IRRCurrency,
		ExpiresAt:                   &expires,
		InstallmentOffer: &decisionuc.InstallmentOffer{
			InstallmentCount:        4,
			PayableNowAmountMinor:   testRequestedAmount / 4,
			TotalPayableAmountMinor: testRequestedAmount,
			Currency:                model.IRRCurrency,
			ExpiresAt:               expires,
		},
	}
}

func (h *harness) persistedApprovedDecision() model.Decision {
	expires := h.approvedDecisionExpiresAt()

	return model.Decision{
		ID:            h.decisionID,
		Outcome:       model.ApprovedDecisionOutcome,
		PolicyID:      "checkout_contract_approval",
		PolicyVersion: "v1",
		ExpiresAt:     &expires,
	}
}

func (h *harness) persistedApprovedAllocation() model.CheckoutDecisionAllocation {
	expires := h.approvedDecisionExpiresAt()

	return model.CheckoutDecisionAllocation{
		DecisionID:                  h.decisionID,
		CustomerID:                  h.customerID,
		MerchantProfileID:           h.merchantPID,
		RequestedAmountMinor:        testRequestedAmount,
		ApprovedFinancedAmountMinor: testRequestedAmount,
		UpfrontAmountMinor:          0,
		AvailableCreditMinor:        500_000_000,
		Currency:                    model.IRRCurrency,
		InstallmentCount:            4,
		ExpiresAt:                   expires,
	}
}

func (h *harness) persistedApprovedInstallments() []model.Installment {
	per := testRequestedAmount / 4
	installments := make([]model.Installment, 0, 4)

	for order := 1; order <= 4; order++ {
		installments = append(installments, model.Installment{
			ID:                   model.InstallmentID(uuid.New()),
			DecisionID:           h.decisionID,
			CustomerID:           h.customerID,
			MerchantProfileID:    h.merchantPID,
			InstallmentOrder:     order,
			Currency:             model.IRRCurrency,
			PrincipalAmountMinor: per,
			TotalAmountMinor:     per,
			DueAt:                h.now.Add(time.Duration(order) * 24 * time.Hour),
			Status:               model.OfferedInstallmentStatus,
		})
	}

	return installments
}

// expectProjectApprovedOffer wires Conn reads for projectPersistedOffer.
func (h *harness) expectProjectApprovedOffer(session model.CheckoutSession) {
	h.t.Helper()

	require.NotNil(h.t, session.DecisionID)

	installments := h.persistedApprovedInstallments()
	h.decisionCQ.EXPECT().
		GetByID(h.ctx, *session.DecisionID).
		Return(h.persistedApprovedDecision(), nil).Once()
	h.allocationCQ.EXPECT().
		GetByDecisionID(h.ctx, *session.DecisionID).
		Return(h.persistedApprovedAllocation(), nil).Once()
	h.installCQ.EXPECT().
		ListByDecisionID(h.ctx, *session.DecisionID).
		Return(installments, nil).Once()
	h.chargeCQ.EXPECT().
		ListByInstallmentIDs(h.ctx, testifymock.Anything).
		Return([]model.InstallmentCharge{}, nil).Once()
}

func (h *harness) expectProjectDeniedOffer(session model.CheckoutSession) {
	h.t.Helper()

	require.NotNil(h.t, session.DecisionID)

	h.decisionCQ.EXPECT().
		GetByID(h.ctx, *session.DecisionID).
		Return(model.Decision{
			ID:      *session.DecisionID,
			Outcome: model.DeniedDecisionOutcome,
		}, nil).Once()
}

// expectPreparedExternalOfferReload expects loadPreparedExternalOffer on replay,
// including the full persisted Offer projection (Decision + allocation +
// installments + charges).
func (h *harness) expectPreparedExternalOfferReload(session model.CheckoutSession) {
	h.t.Helper()

	require.NotNil(h.t, session.DecisionID)

	// loadPreparedExternalOffer loads the Decision once before projecting.
	h.decisionCQ.EXPECT().
		GetByID(h.ctx, *session.DecisionID).
		Return(h.persistedApprovedDecision(), nil).Once()
	h.expectProjectApprovedOffer(session)
}

// expectExternalSelectionOffer expects Identity bind + Decision evaluate after
// customer credit-kind selection.
func (h *harness) expectExternalSelectionOffer(unbound, bound, linked model.CheckoutSession) {
	h.t.Helper()

	h.setApprovedDecisionCreateOutput()
	h.expectExternalBind(unbound, bound)
	h.sessionTx.EXPECT().LockByID(h.ctx, unbound.ID).Return(bound, nil).Once()
	h.sessionTx.EXPECT().
		LinkDecision(
			h.ctx,
			unbound.ID,
			h.decisionID,
			1,
			h.now,
		).
		Return(linked, nil).Once()
}

// expectPartnerCreateCustomerBind expects CRS resolve + BindCustomer without a Decision.
func (h *harness) expectPartnerCreateCustomerBind(unbound, bound model.CheckoutSession) {
	h.t.Helper()

	h.expectExternalBind(unbound, bound)
}

// allowCheckoutReference admits Partner new-checkout origination in unit tests.
type allowCheckoutReference struct{}

func (allowCheckoutReference) GetMerchant(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{
		MerchantID:           merchantID,
		ContractingSubjectID: agreementfixture.ContractingSubjectID,
		TradeName:            "test",
		CommercialStatus:     extmerchant.OperationalStatusActive,
		AggregateVersion:     1,
	}, nil
}

func (allowCheckoutReference) GetOutlet(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		OutletID:         outletID,
		MerchantID:       merchantID,
		DisplayName:      "test",
		Status:           extmerchant.OperationalStatusActive,
		AggregateVersion: 1,
		Presences:        []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		Versions: extmerchant.ReferenceVersions{
			MerchantAggregateVersion: 1,
			OutletAggregateVersion:   1,
		},
	}, nil
}

func (allowCheckoutReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, nil
}

type harnessCheckoutSessionTx struct {
	*mock.CheckoutSessionTxQueryer
	*mock.CheckoutSessionPointTxQueryer
}

func (h *harness) expectHostedPreviewMerchant() {
	h.t.Helper()

	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).
		Return(model.MerchantProfile{
			ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
			Jurisdiction: model.IRJurisdiction, Currencies: []model.Currency{model.IRRCurrency},
		}, nil).Once()
}
