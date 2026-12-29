package v1

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning"
)

type policyV1 struct {
	ref    policy.Ref
	config Configuration
}

// New returns the compiled onboarding policy, independent of deployment.
func New() merchantprovisioning.Policy {
	return policyV1{ref: policy.Ref{ID: "merchant_provisioning", Version: "v1"}, config: Configuration{MaxAmountMinor: platformMaxAmountMinor, MaxTenureMonths: platformMaxTenureMonths, EnableInstallments: true}}
}

// Ref returns the v1 Merchant provisioning policy identity.
func (p policyV1) Ref() policy.Ref { return p.ref }

// Evaluate validates the declared limits and returns the accepted account terms.
func (p policyV1) Evaluate(declaration model.MerchantSelfDeclaration) (merchantprovisioning.Terms, error) {
	// A zero limit must not accidentally acquire the existing unlimited semantics.
	// The platform ceilings also fit the PostgreSQL bigint/integer columns.
	// Accepted declarations are preserved without clamping; checkout policies still apply.
	issues := declarationIssues(declaration, p.config.MaxAmountMinor, p.config.MaxTenureMonths)
	if len(issues) != 0 {
		return merchantprovisioning.Terms{}, &merchantprovisioning.DeclarationError{Issues: issues}
	}

	// Keep the previously selected onboarding terms, now in a versioned
	// policy. They do not vary by deployment and are not merchant declarations.
	kinds := make([]model.CreditKind, 0, 2)
	if p.config.EnableInstallments {
		kinds = append(kinds, model.PayInInstallmentsCreditKind)
	}
	if p.config.EnableMonthly {
		kinds = append(kinds, model.PayNextMonthCreditKind)
	}
	return merchantprovisioning.Terms{
		Limits:           declaration,
		FundingModels:    []model.FundingModel{model.PlatformFundedFundingModel},
		SettlementModels: []model.SettlementModel{model.DirectSettlementModel},
		Currencies:       []model.Currency{model.IRRCurrency},
		RiskTier:         model.LowRiskTier,
		Jurisdiction:     model.IRJurisdiction,
		CreditKinds:      kinds,
	}, nil
}

// PointLimits exposes the same published ceilings and enabled products
// independently of the Merchant SelfDeclaration path.
func (p policyV1) PointLimits() model.PointPurchaseLimits {
	return model.PointPurchaseLimits{
		Currency:                 model.IRRCurrency,
		MaxPurchaseAmountMinor:   p.config.MaxAmountMinor,
		MaxRepaymentTenureMonths: p.config.MaxTenureMonths,
		EnableInstallments:       p.config.EnableInstallments,
		EnableMonthly:            p.config.EnableMonthly,
		ProvisioningPolicy:       model.AgreementPolicyRef{ID: p.ref.ID, Version: p.ref.Version},
	}
}
