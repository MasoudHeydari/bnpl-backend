package decisionuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// UseCase orchestrates governed BNPL decisions.
type UseCase struct {
	managedRuntime               *policymanagementuc.Runtime
	pool                         repo.Pool
	decision                     repo.Decision
	customerProfile              repo.CustomerProfile
	creditAccount                repo.CreditAccount
	merchantProfile                    repo.MerchantProfile
	merchantOutlet                     repo.MerchantOutlet
	merchantFinancingEligibility       repo.MerchantFinancingEligibility
	merchantPurchaseChannelEligibility repo.MerchantPurchaseChannelEligibility
	financingPlan                      repo.FinancingPlan
	agreement                          repo.Agreement
	checkoutDecisionAllocation         repo.CheckoutDecisionAllocation
	policyAssignment                   repo.PolicyAssignment
	installment                        repo.Installment
	installmentCharge                  repo.InstallmentCharge
	outbox                             repo.Outbox
	clock                        clock.Clock
	fingerprintHasher            fingerprint.Hasher
	checkoutPolicies             *checkout.Registry
	defaultCheckoutPolicyRef     policy.Ref
	auditDestination             string
	idGenerator                  identifier.Generator
	// jurisdictions gates NEW Decision creation only. Idempotent replay of an
	// existing Decision must not consult this capability.
	jurisdictions   domaincapability.OriginationJurisdictions
	businessMetrics coremetrics.BusinessMetrics

	// reference admits new Decision origination via Merchant GetOutlet.
	// Idempotent replay never consults it.
	reference extmerchant.ReferenceClient
	versions  repo.MerchantReferenceVersions

	// newCreditUsageGuard fail-closes new Decision origination when collections
	// default (or other) restrictions prohibit new credit usage.
	newCreditUsageGuard NewCreditUsageGuard

	observer Observer
}

// New constructs a decision use case. The registry contains every compiled-in
// checkout policy version; runtime assignment chooses a ref and the code-owned
// default applies only when no explicit assignment exists.
func New(
	pool repo.Pool,
	decision repo.Decision,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	merchantFinancingEligibility repo.MerchantFinancingEligibility,
	merchantPurchaseChannelEligibility repo.MerchantPurchaseChannelEligibility,
	financingPlan repo.FinancingPlan,
	agreement repo.Agreement,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	policyAssignment repo.PolicyAssignment,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	outbox repo.Outbox,
	clk clock.Clock,
	fingerprintHasher fingerprint.Hasher,
	checkoutPolicies *checkout.Registry,
	defaultCheckoutPolicyRef policy.Ref,
	auditDestination string,
	idGenerator identifier.Generator,
	jurisdictions domaincapability.OriginationJurisdictions,
	businessMetrics coremetrics.BusinessMetrics,
	newCreditUsageGuard NewCreditUsageGuard,
	reference extmerchant.ReferenceClient,
	versions repo.MerchantReferenceVersions,
	observer Observer,
) (*UseCase, error) {
	const op = "decisionuc.New"

	if pool == nil || decision == nil || customerProfile == nil ||
		creditAccount == nil ||
		merchantProfile == nil || merchantOutlet == nil ||
		merchantFinancingEligibility == nil ||
		merchantPurchaseChannelEligibility == nil ||
		financingPlan == nil ||
		agreement == nil ||
		checkoutDecisionAllocation == nil || policyAssignment == nil ||
		installment == nil || installmentCharge == nil ||
		outbox == nil || clk == nil || fingerprintHasher == nil ||
		checkoutPolicies == nil || defaultCheckoutPolicyRef.ID == "" || defaultCheckoutPolicyRef.Version == "" || auditDestination == "" || idGenerator == nil {
		return nil, fmt.Errorf("%s: decision use case dependencies are required", op)
	}

	if jurisdictions == nil {
		return nil, fmt.Errorf("%s: jurisdiction capability is required", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	if newCreditUsageGuard == nil {
		return nil, fmt.Errorf("%s: new credit usage guard is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if reference == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		pool:                               pool,
		decision:                           decision,
		customerProfile:                    customerProfile,
		creditAccount:                      creditAccount,
		merchantProfile:                    merchantProfile,
		merchantOutlet:                     merchantOutlet,
		merchantFinancingEligibility:       merchantFinancingEligibility,
		merchantPurchaseChannelEligibility: merchantPurchaseChannelEligibility,
		financingPlan:                      financingPlan,
		agreement:                          agreement,
		checkoutDecisionAllocation:         checkoutDecisionAllocation,
		policyAssignment:                   policyAssignment,
		installment:                        installment,
		installmentCharge:                  installmentCharge,
		outbox:                             outbox,
		clock:                              clk,
		fingerprintHasher:                  fingerprintHasher,
		checkoutPolicies:                   checkoutPolicies,
		defaultCheckoutPolicyRef:           defaultCheckoutPolicyRef,
		auditDestination:                   auditDestination,
		idGenerator:                        idGenerator,
		jurisdictions:                      jurisdictions,
		businessMetrics:                    businessMetrics,
		newCreditUsageGuard:                newCreditUsageGuard,
		reference:                          reference,
		versions:                           versions,
		observer:                           observer,
	}, nil
}

// WithManagedPolicies wires the mandatory shared policy runtime before serving
// requests. A nil runtime is a wiring error; methods never re-check it.
func (uc *UseCase) WithManagedPolicies(runtime *policymanagementuc.Runtime) error {
	const op = "decisionuc.UseCase.WithManagedPolicies"

	if runtime == nil {
		return fmt.Errorf("%s: managed policy runtime is required", op)
	}

	uc.managedRuntime = runtime

	return nil
}
