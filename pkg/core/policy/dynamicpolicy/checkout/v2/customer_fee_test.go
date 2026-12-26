package v2_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	v2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
)

func TestBuildInstallmentSchedule_CustomerFeePerOrderOnPrincipal(t *testing.T) {
	t.Parallel()

	result, err := v2.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC),
		FinancedAmountMinor: 90_000,
		InstallmentCount:    3,
		BaseFee: func(order int, principalMinor uint64) (uint64, error) {
			rate := model.RateBPS(100)
			if order == 1 {
				rate = 300
			}

			return model.ApplyBPS(principalMinor, rate)
		},
	})
	require.NoError(t, err)
	require.Len(t, result.Installments, 3)

	// 30_000 principal each; non-zero first-installment fee is supported.
	require.Equal(t, uint64(900), result.Installments[0].BaseFeeAmountMinor)
	require.Equal(t, uint64(30_900), result.Installments[0].TotalAmountMinor)
	require.Equal(t, uint64(300), result.Installments[1].BaseFeeAmountMinor)
	require.Equal(t, uint64(30_300), result.Installments[2].TotalAmountMinor)
}
