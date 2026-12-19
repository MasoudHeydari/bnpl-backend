package model_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestExecutableFinancingSchedulesSeparateMonthlyAndGenericInstallments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		kind    model.CreditKind
		count   int
		upfront bool
	}{
		{"three_deferred", model.PayInInstallmentsCreditKind, 3, false},
		{"four_upfront", model.PayInInstallmentsCreditKind, 4, true},
		{"five_upfront", model.PayInInstallmentsCreditKind, 5, true},
		{"monthly", model.PayNextMonthCreditKind, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			schedule, err := model.DefaultFinancingSchedule(tc.kind, tc.count, tc.upfront)
			require.NoError(t, err)
			raw, err := json.Marshal(schedule)
			require.NoError(t, err)
			version := model.FinancingPlanVersion{ScheduleJSON: raw, InstallmentCount: tc.count, InitialPaymentRequired: tc.upfront}
			require.NoError(t, version.ValidateExecutableCheckoutSchedule(tc.kind))

			last := &schedule.Installments[len(schedule.Installments)-1]
			if tc.kind == model.PayNextMonthCreditKind {
				last.DueKind = model.MonthsAfterPurchaseFinancingDue
				last.Months = 1
			} else {
				last.Months++
			}

			raw, err = json.Marshal(schedule)
			require.NoError(t, err)
			version.ScheduleJSON = raw
			require.ErrorIs(t, version.ValidateExecutableCheckoutSchedule(tc.kind), model.ErrFinancingPlanScheduleUnsupported)
		})
	}
}
