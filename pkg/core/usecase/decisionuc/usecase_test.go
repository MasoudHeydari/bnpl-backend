package decisionuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"

	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

func testCheckoutRegistry(t *testing.T) *checkout.Registry {
	t.Helper()

	registry, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	return registry
}

func TestNew_ConstructsWithValidDependencies(t *testing.T) {
	t.Parallel()

	uc, err := New(
		mock.NewPool(t),
		mock.NewDecision(t),
		mock.NewCustomerProfile(t),
		mock.NewCreditAccount(t),
		mock.NewMerchantProfile(t),
		mock.NewMerchantOutlet(t),
		StubMerchantFinancingEligibility(),
		StubMerchantPurchaseChannelEligibility(),
		StubFinancingPlanCatalog(),
		StubAgreementRepo(),
		mock.NewCheckoutDecisionAllocation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewOutbox(t),
		mock.NewClock(t),
		sha256fingerprint.New(),
		testCheckoutRegistry(t),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		mustTestJurisdictions(t),
		metricsnoop.New(),
		AllowAllNewCreditUsage{},
		AllowNewCheckoutReference{},
		merchantversions.New(),
		newInternalTestObserver(t),
		managedpolicyfixture.NewRuntime(t, mock.NewClock(t)),
	)
	require.NoError(t, err)
	require.NotNil(t, uc)
}

func TestNew_RequiresCreditAccount(t *testing.T) {
	t.Parallel()

	_, err := New(
		mock.NewPool(t),
		mock.NewDecision(t),
		mock.NewCustomerProfile(t),
		nil,
		mock.NewMerchantProfile(t),
		mock.NewMerchantOutlet(t),
		StubMerchantFinancingEligibility(),
		StubMerchantPurchaseChannelEligibility(),
		StubFinancingPlanCatalog(),
		StubAgreementRepo(),
		mock.NewCheckoutDecisionAllocation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewOutbox(t),
		mock.NewClock(t),
		sha256fingerprint.New(),
		testCheckoutRegistry(t),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		mustTestJurisdictions(t),
		metricsnoop.New(),
		AllowAllNewCreditUsage{},
		AllowNewCheckoutReference{},
		merchantversions.New(),
		newInternalTestObserver(t),
		managedpolicyfixture.NewRuntime(t, mock.NewClock(t)),
	)
	require.Error(t, err)
	require.ErrorContains(t, err, "credit account repository is required")
}

func TestNew_RequiresCheckoutPolicy(t *testing.T) {
	t.Parallel()

	_, err := New(
		mock.NewPool(t),
		mock.NewDecision(t),
		mock.NewCustomerProfile(t),
		mock.NewCreditAccount(t),
		mock.NewMerchantProfile(t),
		mock.NewMerchantOutlet(t),
		StubMerchantFinancingEligibility(),
		StubMerchantPurchaseChannelEligibility(),
		StubFinancingPlanCatalog(),
		StubAgreementRepo(),
		mock.NewCheckoutDecisionAllocation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewOutbox(t),
		mock.NewClock(t),
		sha256fingerprint.New(),
		nil,
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		mustTestJurisdictions(t),
		metricsnoop.New(),
		AllowAllNewCreditUsage{},
		AllowNewCheckoutReference{},
		merchantversions.New(),
		newInternalTestObserver(t),
		managedpolicyfixture.NewRuntime(t, mock.NewClock(t)),
	)
	require.Error(t, err)
	require.ErrorContains(t, err, "historical checkout policy registry is required")
}

func TestNew_RequiresJurisdictionCapability(t *testing.T) {
	t.Parallel()

	_, err := New(
		mock.NewPool(t),
		mock.NewDecision(t),
		mock.NewCustomerProfile(t),
		mock.NewCreditAccount(t),
		mock.NewMerchantProfile(t),
		mock.NewMerchantOutlet(t),
		StubMerchantFinancingEligibility(),
		StubMerchantPurchaseChannelEligibility(),
		StubFinancingPlanCatalog(),
		StubAgreementRepo(),
		mock.NewCheckoutDecisionAllocation(t),
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewOutbox(t),
		mock.NewClock(t),
		sha256fingerprint.New(),
		testCheckoutRegistry(t),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		nil,
		metricsnoop.New(),
		AllowAllNewCreditUsage{},
		AllowNewCheckoutReference{},
		merchantversions.New(),
		newInternalTestObserver(t),
		managedpolicyfixture.NewRuntime(t, mock.NewClock(t)),
	)
	require.Error(t, err)
	require.ErrorContains(t, err, "jurisdiction capability is required")
}

func mustTestJurisdictions(t *testing.T) *domaincapability.Jurisdictions {
	t.Helper()

	caps, err := domaincapability.NewJurisdictions([]model.Jurisdiction{model.IRJurisdiction})
	require.NoError(t, err)

	return caps
}

// newInternalTestObserver returns a DecisionObserver for white-box tests.
func newInternalTestObserver(t *testing.T) *mock.DecisionObserver {
	t.Helper()

	observer := mock.NewDecisionObserver(t)
	observer.EXPECT().EvaluationStarted(testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().AvailableCreditChecked(
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
	).Maybe()
	observer.EXPECT().DecisionApproved(testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().DecisionPartiallyApproved(testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().DecisionDenied(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().DecisionPersisted(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().DecisionReplayed(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().OfferExpired(testifymock.Anything, testifymock.Anything).Maybe()
	observer.EXPECT().OfferInvalidated(testifymock.Anything, testifymock.Anything, testifymock.Anything).Maybe()

	return observer
}

func TestNew_RequiresManagedPolicyRuntime(t *testing.T) {
	t.Parallel()

	construct := func(runtime *policymanagementuc.Runtime) (*UseCase, error) {
		return New(
			mock.NewPool(t),
			mock.NewDecision(t),
			mock.NewCustomerProfile(t),
			mock.NewCreditAccount(t),
			mock.NewMerchantProfile(t),
			mock.NewMerchantOutlet(t),
			StubMerchantFinancingEligibility(),
			StubMerchantPurchaseChannelEligibility(),
			StubFinancingPlanCatalog(),
			StubAgreementRepo(),
			mock.NewCheckoutDecisionAllocation(t),
			mock.NewInstallment(t),
			mock.NewInstallmentCharge(t),
			mock.NewOutbox(t),
			mock.NewClock(t),
			sha256fingerprint.New(),
			testCheckoutRegistry(t),
			"bnpl.audit.events.v1",
			mock.NewIdentifierGenerator(t),
			mustTestJurisdictions(t),
			metricsnoop.New(),
			AllowAllNewCreditUsage{},
			AllowNewCheckoutReference{},
			merchantversions.New(),
			newInternalTestObserver(t),
			runtime,
		)
	}

	_, err := construct(nil)
	require.ErrorContains(t, err, "managed policy runtime is required")
	_, err = construct(&policymanagementuc.Runtime{})
	require.ErrorContains(t, err, "managed policy runtime is required")
}
