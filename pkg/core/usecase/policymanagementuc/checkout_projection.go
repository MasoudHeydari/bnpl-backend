package policymanagementuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

// checkoutPolicyWithPlan preserves evaluation behavior while carrying the
// identity resolved or frozen by BNPL, separately from evaluator terms.
type checkoutPolicyWithPlan struct {
	checkout.Policy
	plan model.FinancingPlanPresentation
}

func (p checkoutPolicyWithPlan) Terms() checkout.Terms {
	terms := p.Policy.Terms()
	terms.FinancingPlan = p.plan

	return terms
}

func bindCheckoutPlanPresentation(
	evaluator checkout.Policy,
	code string,
	version model.FinancingPlanVersion,
) checkout.Policy {
	return checkoutPolicyWithPlan{
		Policy: evaluator,
		plan: model.FinancingPlanPresentation{
			Code:                   code,
			Version:                version.Version,
			InstallmentCount:       version.InstallmentCount,
			InitialPaymentRequired: version.InitialPaymentRequired,
		},
	}
}
