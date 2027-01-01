package v1

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPaymentAmountLimitsIRR(t *testing.T) {
	t.Parallel()

	for _, amount := range []uint64{1, 1_999_999_999, 2_000_000_000} {
		require.NoError(t, ValidateAmount(model.IRRCurrency, amount))
	}
	for _, amount := range []uint64{0, 2_000_000_001, uint64(math.MaxInt64) + 1, math.MaxUint64} {
		require.Error(t, ValidateAmount(model.IRRCurrency, amount))
	}
	var failure *cerr.Error
	require.ErrorAs(t, ValidateAmount(model.IRRCurrency, 2_000_000_001), &failure)
	require.Equal(t, cerr.CodeInvalidArgument, failure.Code)
	require.Equal(t, uint64(2_000_000_000), failure.MessageParams["maximum"])
	require.Equal(t, "PAYMENT_LIMIT_EXCEEDED", failure.Details.Violations[0].Code)
	// The payment limit is fixed in IRR; it is not a credit limit or an
	// invented equivalent cap in another currency.
	require.NoError(t, ValidateAmount(model.USDCurrency, math.MaxInt64))
	require.Error(t, ValidateAmount(model.USDCurrency, math.MaxUint64))
}

func TestCollectionCountLimits(t *testing.T) {
	t.Parallel()

	for _, count := range []int{1, 49, 50, 51, 99, 100} {
		require.NoError(t, ValidateItemCount(count))
	}
	for _, count := range []int{0, 101} {
		require.Error(t, ValidateItemCount(count))
	}

	for _, count := range []int{7, 8} {
		require.NoError(t, ValidateComponentCounts(count, 199))
		require.NoError(t, ValidateAllocationCounts(count, 399))
	}
	require.Error(t, ValidateComponentCounts(9, 199))
	require.Error(t, ValidateAllocationCounts(9, 399))
	require.NoError(t, ValidateComponentCounts(8, 200))
	require.Error(t, ValidateComponentCounts(8, 201))
	require.NoError(t, ValidateAllocationCounts(8, 400))
	require.Error(t, ValidateAllocationCounts(8, 401))
}

func TestCollectionByteLimits(t *testing.T) {
	t.Parallel()

	require.NoError(t, ValidateRequestBytes(256*1024-1))
	require.NoError(t, ValidateRequestBytes(256*1024))
	require.Error(t, ValidateRequestBytes(256*1024+1))
	require.NoError(t, ValidateEstimatedResponseBytes(512*1024-1))
	require.NoError(t, ValidateEstimatedResponseBytes(512*1024))
	require.Error(t, ValidateEstimatedResponseBytes(512*1024+1))
}
