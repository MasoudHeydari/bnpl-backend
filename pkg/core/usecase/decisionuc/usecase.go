package decisionuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// UseCase orchestrates governed BNPL decisions.
type UseCase struct {
	managedRuntime                     *policymanagementuc.Runtime
	pool                               repo.Pool
	decision                           repo.Decision
	customerProfile                    repo.CustomerProfile
	creditAccount                      repo.CreditAccount
	merchantProfile                    repo.MerchantProfile
	merchantOutlet                     repo.MerchantOutlet
	merchantFinancingEligibility       repo.MerchantFinancingEligibility
	merchantPurchaseChannelEligibility repo.MerchantPurchaseChannelEligibility
	financingPlan                      repo.FinancingPlan
	agreement                          repo.Agreement
	checkoutDecisionAllocation         repo.CheckoutDecisionAllocation
	installment                        repo.Installment
	installmentCharge                  repo.InstallmentCharge
	outbox                             repo.Outbox
	clock                              clock.Clock
	fingerprintHasher                  fingerprint.Hasher
	checkoutPolicies                   *checkout.Registry
	auditDestination                   string
	idGenerator                        identifier.Generator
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
// checkout policy version used for historical compiled decisions. The managed
// policy runtime governs new decisions.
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
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	outbox repo.Outbox,
	clk clock.Clock,
	fingerprintHasher fingerprint.Hasher,
	checkoutPolicies *checkout.Registry,
	auditDestination string,
	idGenerator identifier.Generator,
	jurisdictions domaincapability.OriginationJurisdictions,
	businessMetrics coremetrics.BusinessMetrics,
	newCreditUsageGuard NewCreditUsageGuard,
	reference extmerchant.ReferenceClient,
	versions repo.MerchantReferenceVersions,
	observer Observer,
	managedRuntime *policymanagementuc.Runtime,
) (*UseCase, error) {
	const op = "decisionuc.New"

	if err := managedRuntime.Validate(); err != nil {
		return nil, fmt.Errorf("%s: managed policy runtime is required: %w", op, err)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if decision == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if creditAccount == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if merchantOutlet == nil {
		return nil, fmt.Errorf("%s: merchant outlet repository is required", op)
	}

	if merchantFinancingEligibility == nil {
		return nil, fmt.Errorf("%s: merchant financing eligibility repository is required", op)
	}

	if merchantPurchaseChannelEligibility == nil {
		return nil, fmt.Errorf("%s: merchant purchase channel eligibility repository is required", op)
	}

	if financingPlan == nil {
		return nil, fmt.Errorf("%s: financing plan repository is required", op)
	}

	if agreement == nil {
		return nil, fmt.Errorf("%s: agreement repository is required", op)
	}

	if checkoutDecisionAllocation == nil {
		return nil, fmt.Errorf("%s: checkout decision allocation repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint hasher is required", op)
	}

	if checkoutPolicies == nil {
		return nil, fmt.Errorf("%s: historical checkout policy registry is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: identifier generator is required", op)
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
		managedRuntime:                     managedRuntime,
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
		installment:                        installment,
		installmentCharge:                  installmentCharge,
		outbox:                             outbox,
		clock:                              clk,
		fingerprintHasher:                  fingerprintHasher,
		checkoutPolicies:                   checkoutPolicies,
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
