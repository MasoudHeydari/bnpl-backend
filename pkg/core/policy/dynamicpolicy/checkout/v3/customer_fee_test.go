package v3

import (
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

func TestMonthlySingleInstallmentSupportsFirstInstallmentFee(t *testing.T) {
	t.Parallel()

	policy := New()

	schedule, err := policy.BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 time.Date(2026, time.March, 21, 12, 0, 0, 0, time.UTC),
		FinancedAmountMinor: 10_000,
		InstallmentCount:    1,
		BaseFee: func(order int, principalMinor uint64) (uint64, error) {
			return model.ApplyBPS(principalMinor, 150)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	first := schedule.Installments[0]
	if first.BaseFeeAmountMinor != 150 || first.TotalAmountMinor != 10_150 {
		t.Fatalf("unexpected fee schedule: %+v", first)
	}

	plan, err := policy.BuildContractPlan(checkout.ContractPlanInput{
		RequestedAmountMinor:                 10_000,
		FinancedAmountMinor:                  10_000,
		FirstInstallmentPrincipalAmountMinor: 10_000,
		FirstInstallmentBaseFeeAmountMinor:   first.BaseFeeAmountMinor,
		FirstInstallmentTotalAmountMinor:     first.TotalAmountMinor,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The fee never changes exposure, receivable, or activation cash.
	if plan.ActiveExposureAmountMinor != 10_000 || plan.ReceivableAmountMinor != 10_000 ||
		plan.InitialPaymentAmountMinor != 0 || plan.CollectedCashAmountMinor != 0 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
}
