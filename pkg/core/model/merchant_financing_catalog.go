package model

// PayInFourInstallmentCount is the installment count of the pay-in-4 plan, the
// only financing plan merchants may currently request.
const PayInFourInstallmentCount = 4

// FinancingPlanCatalogRule describes how a financing plan is exposed to
// merchants in the current catalog.
//
// Until administrators own explicit visible/requestable flags on financing
// plans, the rule is derived from the plan's credit kind and installment
// count. A requestable plan is never auto-active: an administrator must still
// approve the merchant's eligibility, and credit sales additionally require a
// valid agreement and the local BNPL status gates.
type FinancingPlanCatalogRule struct {
	// Visible reports whether merchants may see the plan in their catalog.
	Visible bool

	// Requestable reports whether a merchant may request eligibility for the
	// plan.
	Requestable bool
}

// CatalogRuleForFinancingPlan derives the catalog rule from the plan's credit
// kind and the installment count of its current version.
//
//   - pay_next_month ("monthly") plans are visible only.
//   - pay_in_installments plans with exactly four installments (pay-in-4) are
//     visible and requestable.
//   - every other plan is visible only.
//
// Retired and draft plans are neither visible nor requestable.
func CatalogRuleForFinancingPlan(plan FinancingPlan, installmentCount int) FinancingPlanCatalogRule {
	if plan.Status != ActiveFinancingPlanStatus {
		return FinancingPlanCatalogRule{}
	}

	switch plan.CreditKind {
	case PayNextMonthCreditKind:
		return FinancingPlanCatalogRule{Visible: true}

	case PayInInstallmentsCreditKind:
		return FinancingPlanCatalogRule{
			Visible:     true,
			Requestable: installmentCount == PayInFourInstallmentCount,
		}

	default:
		return FinancingPlanCatalogRule{Visible: true}
	}
}
