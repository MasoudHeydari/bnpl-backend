package model

import (
	"errors"
	"fmt"
)

// ErrFinancingPlanScheduleUnsupported is a defined execution limitation. A
// malformed persisted schedule remains a distinct data error.
var ErrFinancingPlanScheduleUnsupported = errors.New("financing schedule is not executable by the current checkout evaluator")

// FinancingPlanCatalogRule controls merchant discovery and self-service
// application. Approval, effective contractual/legal eligibility and
// purchase admission are independently evaluated.
type FinancingPlanCatalogRule struct {
	Visible     bool
	Requestable bool
}

// CatalogRuleForFinancingPlan uses explicit commercial controls, never plan
// code, number of installments, or mere registration of a credit kind.
func CatalogRuleForFinancingPlan(plan FinancingPlan, version FinancingPlanVersion) FinancingPlanCatalogRule {
	if plan.Status != ActiveFinancingPlanStatus || version.PlanID != plan.ID || version.Version != plan.CurrentVersion || !version.IsPublished() {
		return FinancingPlanCatalogRule{}
	}

	return FinancingPlanCatalogRule{Visible: plan.CatalogVisible, Requestable: plan.CatalogVisible && plan.CatalogRequestable && plan.CreditKind.IsEnabled()}
}

// ValidateExecutableCheckoutSchedule checks whether the existing versioned
// checkout policies execute the authored material schedule exactly. It does
// not change historical evaluator semantics. A future cadence or due-date
// shape needs its own evaluator before the plan can be advertised as enabled.
func (v FinancingPlanVersion) ValidateExecutableCheckoutSchedule(kind CreditKind) error {
	_, err := v.ExecutableCheckoutSchedule(kind)
	return err
}

// ExecutableCheckoutSchedule returns the validated schedule in one decode so
// callers can inspect the material terms without duplicating execution rules.
func (v FinancingPlanVersion) ExecutableCheckoutSchedule(kind CreditKind) (FinancingSchedule, error) {
	const op = "model.FinancingPlanVersion.ExecutableCheckoutSchedule"

	schedule, err := v.Schedule()
	if err != nil {
		return FinancingSchedule{}, err
	}

	if err := schedule.Validate(v.InstallmentCount, v.InitialPaymentRequired); err != nil {
		return FinancingSchedule{}, err
	}

	switch kind {
	case PayNextMonthCreditKind:
		if v.InstallmentCount == 1 && !v.InitialPaymentRequired && schedule.Installments[0].DueKind == NextJalaliMonthStartFinancingDue {
			return schedule, nil
		}

	case PayInInstallmentsCreditKind:
		for i, entry := range schedule.Installments {
			if v.InitialPaymentRequired && i == 0 {
				if entry.DueKind != AtPurchaseFinancingDue {
					return FinancingSchedule{}, fmt.Errorf(
						"%s: %w: checkout requires the first installment at purchase",
						op,
						ErrFinancingPlanScheduleUnsupported,
					)
				}

				continue
			}

			months := i + 1
			if v.InitialPaymentRequired {
				months--
			}

			if entry.DueKind != MonthsAfterPurchaseFinancingDue || entry.Months != months {
				return FinancingSchedule{}, fmt.Errorf(
					"%s: %w: checkout requires sequential whole Jalali-month offsets",
					op,
					ErrFinancingPlanScheduleUnsupported,
				)
			}
		}

		return schedule, nil
	}

	return FinancingSchedule{}, fmt.Errorf(
		"%s: %w: due-date shape does not match the credit-kind evaluator",
		op,
		ErrFinancingPlanScheduleUnsupported,
	)
}
