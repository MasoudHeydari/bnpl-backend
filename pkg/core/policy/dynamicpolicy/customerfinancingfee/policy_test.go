package customerfinancingfee_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
)

func TestDecodeConfiguration_RejectsInvalid(t *testing.T) {
	t.Parallel()

	_, err := customerfinancingfee.DecodeConfiguration(json.RawMessage(`{
		"first_installment_rate_bps":0,
		"subsequent_installment_rate_bps":0,
		"currency":"EUR"
	}`))
	require.Error(t, err)

	_, err = customerfinancingfee.DecodeConfiguration(json.RawMessage(`{
		"first_installment_rate_bps":-1,
		"subsequent_installment_rate_bps":0,
		"currency":"IRR"
	}`))
	require.Error(t, err)

	_, err = customerfinancingfee.DecodeConfiguration(json.RawMessage(`{
		"first_installment_rate_bps":0,
		"currency":"IRR"
	}`))
	require.Error(t, err)
}

func TestDecodeAndEvaluate_ExplicitZeroFirst(t *testing.T) {
	t.Parallel()

	raw := json.RawMessage(`{
		"first_installment_rate_bps":0,
		"subsequent_installment_rate_bps":250,
		"currency":"IRR"
	}`)
	cfg, err := customerfinancingfee.DecodeConfiguration(raw)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(0), cfg.FirstInstallmentRateBPS)

	p, err := customerfinancingfee.NewConfigured(policy.Ref{ID: "sim", Version: "v1"}, raw)
	require.NoError(t, err)

	first, err := p.Evaluate(1)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(0), first.RateBPS)

	second, err := p.Evaluate(2)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(250), second.RateBPS)

	third, err := p.Evaluate(3)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(250), third.RateBPS)

	_, err = p.Evaluate(0)
	require.Error(t, err)

	fee, err := model.ApplyBPS(40_000_000, second.RateBPS)
	require.NoError(t, err)
	require.Equal(t, uint64(1_000_000), fee)
}

func TestFamily_Validate(t *testing.T) {
	t.Parallel()

	f := customerfinancingfee.Family()
	require.Equal(t, customerfinancingfee.FamilyCode, f.Code)
	require.NoError(t, f.Validate(json.RawMessage(`{
		"first_installment_rate_bps":0,
		"subsequent_installment_rate_bps":0,
		"currency":"IRR"
	}`)))
}
