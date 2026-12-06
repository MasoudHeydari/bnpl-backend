package v1_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	v1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
)

// feeByOrder applies a rate per installment order to PRINCIPAL only, exactly
// as the customer_financing_fee evaluator does.
func feeByOrder(rates map[int]model.RateBPS) checkout.InstallmentBaseFeeFunc {
	return func(order int, principalMinor uint64) (uint64, error) {
		return model.ApplyBPS(principalMinor, rates[order])
	}
}

func TestBuildInstallmentSchedule_FirstInstallmentFeeIsPrincipalOnlyNotUpfront(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)

	// 100_000 financed over 4 = 25_000 principal each; 25_000 upfront rides on #1.
	result, err := v1.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 now,
		FinancedAmountMinor: 100_000,
		UpfrontAmountMinor:  25_000,
		InstallmentCount:    4,
		BaseFee:             feeByOrder(map[int]model.RateBPS{1: 200, 2: 100, 3: 100, 4: 100}),
	})
	require.NoError(t, err)

	first := result.Installments[0]
	require.Equal(t, uint64(25_000), first.PrincipalAmountMinor)
	require.Equal(t, uint64(25_000), first.UpfrontAmountMinor)
	// 2% of principal (500), not 2% of principal+upfront (1_000).
	require.Equal(t, uint64(500), first.BaseFeeAmountMinor)
	require.Equal(t, uint64(50_500), first.TotalAmountMinor)

	for _, installment := range result.Installments[1:] {
		require.Equal(t, uint64(250), installment.BaseFeeAmountMinor)
		require.Equal(t, uint64(25_250), installment.TotalAmountMinor)
	}
}

func TestBuildInstallmentSchedule_FeeRoundsHalfUpOnPrincipalRemainder(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)

	// 100_003 over 4: first principal 25_003, others 25_000. 1 bps of 25_003
	// is 2.5003 -> 3; of 25_000 is 2.5 -> 3 (half-up).
	result, err := v1.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 now,
		FinancedAmountMinor: 100_003,
		InstallmentCount:    4,
		BaseFee:             feeByOrder(map[int]model.RateBPS{1: 1, 2: 1, 3: 1, 4: 1}),
	})
	require.NoError(t, err)

	require.Equal(t, uint64(25_003), result.Installments[0].PrincipalAmountMinor)
	require.Equal(t, uint64(3), result.Installments[0].BaseFeeAmountMinor)
	require.Equal(t, uint64(3), result.Installments[1].BaseFeeAmountMinor)
}

func TestBuildInstallmentSchedule_NilBaseFeeMeansZeroFee(t *testing.T) {
	t.Parallel()

	result, err := v1.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC),
		FinancedAmountMinor: 100_000,
		InstallmentCount:    4,
	})
	require.NoError(t, err)

	for _, installment := range result.Installments {
		require.Zero(t, installment.BaseFeeAmountMinor)
	}
}

func TestBuildInstallmentSchedule_BaseFeeErrorFailsClosed(t *testing.T) {
	t.Parallel()

	_, err := v1.New().BuildInstallmentSchedule(checkout.ScheduleInput{
		Now:                 time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC),
		FinancedAmountMinor: 100_000,
		InstallmentCount:    4,
		BaseFee: func(int, uint64) (uint64, error) {
			return 0, errors.New("fee policy unavailable")
		},
	})
	require.Error(t, err)
}

func TestBuildContractPlan_FirstInstallmentFeeIsCustomerPaidButNotEntitlementOrExposure(t *testing.T) {
	t.Parallel()

	plan, err := v1.New().BuildContractPlan(checkout.ContractPlanInput{
		RequestedAmountMinor:                 125_000,
		FinancedAmountMinor:                  100_000,
		UpfrontAmountMinor:                   25_000,
		FirstInstallmentPrincipalAmountMinor: 25_000,
		FirstInstallmentBaseFeeAmountMinor:   500,
		FirstInstallmentTotalAmountMinor:     50_500,
	})
	require.NoError(t, err)

	// Customer pays upfront + first principal + first fee.
	require.Equal(t, uint64(50_500), plan.InitialPaymentAmountMinor)
	require.Equal(t, uint64(500), plan.InitialPaymentFeeAmountMinor)

	// Merchant entitlement cash, exposure and receivable exclude the fee.
	require.Equal(t, uint64(50_000), plan.CollectedCashAmountMinor)
	require.Equal(t, uint64(75_000), plan.ActiveExposureAmountMinor)
	require.Equal(t, uint64(75_000), plan.ReceivableAmountMinor)
	require.Equal(t, plan.CollectedCashAmountMinor+plan.ReceivableAmountMinor, uint64(125_000))
	require.True(t, plan.FirstInstallmentPaidOnActivation)
}

func TestBuildContractPlan_RejectsFirstTotalThatIgnoresFee(t *testing.T) {
	t.Parallel()

	_, err := v1.New().BuildContractPlan(checkout.ContractPlanInput{
		RequestedAmountMinor:                 125_000,
		FinancedAmountMinor:                  100_000,
		UpfrontAmountMinor:                   25_000,
		FirstInstallmentPrincipalAmountMinor: 25_000,
		FirstInstallmentBaseFeeAmountMinor:   500,
		FirstInstallmentTotalAmountMinor:     50_000,
	})
	require.Error(t, err)
}
