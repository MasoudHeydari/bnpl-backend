package customerfinancingfee_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
)

func TestFeeForPrincipal_FirstAndSubsequentOrdersHalfUp(t *testing.T) {
	t.Parallel()

	ref := policy.Ref{ID: "p", Version: "1"}

	selected, err := customerfinancingfee.NewConfigured(ref, json.RawMessage(`{
		"first_installment_rate_bps":250,
		"subsequent_installment_rate_bps":100,
		"currency":"IRR"
	}`))
	require.NoError(t, err)
	require.Equal(t, ref, selected.Ref())

	first, err := selected.FeeForPrincipal(1, 25_000)
	require.NoError(t, err)
	require.Equal(t, uint64(625), first)

	// 100 bps of 25_050 = 250.5 -> 251 (half-up).
	later, err := selected.FeeForPrincipal(2, 25_050)
	require.NoError(t, err)
	require.Equal(t, uint64(251), later)

	_, err = selected.FeeForPrincipal(0, 25_000)
	require.Error(t, err)
}

func TestFeeForPrincipal_ZeroFirstInstallmentRateIsExplicit(t *testing.T) {
	t.Parallel()

	selected, err := customerfinancingfee.NewConfigured(policy.Ref{ID: "p", Version: "1"}, json.RawMessage(`{
		"first_installment_rate_bps":0,
		"subsequent_installment_rate_bps":100,
		"currency":"IRR"
	}`))
	require.NoError(t, err)

	first, err := selected.FeeForPrincipal(1, 25_000)
	require.NoError(t, err)
	require.Zero(t, first)

	later, err := selected.FeeForPrincipal(3, 25_000)
	require.NoError(t, err)
	require.Equal(t, uint64(250), later)
}
