//go:build development

package fastdev_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/fastdev"
)

func TestBuildInstallmentSchedule_FastDevCustomerFeeOnPrincipalOnly(t *testing.T) {
	t.Parallel()

	result, err := fastdev.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC),
		FinancedAmountMinor: 100_000,
		UpfrontAmountMinor:  25_000,
		InstallmentCount:    4,
		BaseFee: func(order int, principalMinor uint64) (uint64, error) {
			rate := model.RateBPS(100)
			if order == 1 {
				rate = 200
			}

			return model.ApplyBPS(principalMinor, rate)
		},
	})
	require.NoError(t, err)

	first := result.Installments[0]
	require.Equal(t, uint64(500), first.BaseFeeAmountMinor)
	require.Equal(t, uint64(50_500), first.TotalAmountMinor)
	require.Equal(t, uint64(250), result.Installments[1].BaseFeeAmountMinor)
}
