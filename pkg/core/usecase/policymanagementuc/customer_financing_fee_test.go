package policymanagementuc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestCurrentCustomerFinancingFees_MissingPolicyFailsClosed(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	_, err := runtime.CurrentCustomerFinancingFees(
		context.Background(),
		mock.NewTx(t),
		policymanagementuc.CustomerFinancingFeeQuery{
			FinancingPlanCode: "pay_in_4_upfront",
			InstallmentCount:  4,
		},
	)
	require.Error(t, err)
	require.True(t, errors.Is(err, dynamicpolicy.ErrNotConfigured))
}

func TestCurrentCustomerFinancingFees_ExplicitZeroRateIsAllowed(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(
		t,
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		managedpolicyfixture.WithCustomerFinancingFee(0, 0),
	)

	fees, err := runtime.CurrentCustomerFinancingFees(
		context.Background(),
		mock.NewTx(t),
		policymanagementuc.CustomerFinancingFeeQuery{
			FinancingPlanCode: "pay_in_4_upfront",
			InstallmentCount:  4,
		},
	)
	require.NoError(t, err)

	for order := 1; order <= 4; order++ {
		fee, feeErr := fees.BaseFee(order, 100_000)
		require.NoError(t, feeErr)
		require.Zero(t, fee)

		evaluation, ok := fees.Evaluation(order)
		require.True(t, ok)
		require.Equal(t, model.RateBPS(0), evaluation.RateBPS)
		require.Equal(t, "customer_financing_fee_test", evaluation.PolicyRef.ID)
	}
}

func TestCurrentCustomerFinancingFees_ConfiguredRatesApply(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(
		t,
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		managedpolicyfixture.WithCustomerFinancingFee(200, 100),
	)

	fees, err := runtime.CurrentCustomerFinancingFees(
		context.Background(),
		mock.NewTx(t),
		policymanagementuc.CustomerFinancingFeeQuery{
			FinancingPlanCode: "pay_in_4_upfront",
			InstallmentCount:  2,
		},
	)
	require.NoError(t, err)

	first, err := fees.BaseFee(1, 100_000)
	require.NoError(t, err)
	require.Equal(t, uint64(2_000), first)

	second, err := fees.BaseFee(2, 100_000)
	require.NoError(t, err)
	require.Equal(t, uint64(1_000), second)
}
