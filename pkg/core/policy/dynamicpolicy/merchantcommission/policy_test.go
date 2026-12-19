package merchantcommission_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
)

func TestDecodeConfiguration_RejectsUnknownAndOutOfRange(t *testing.T) {
	t.Parallel()

	_, err := merchantcommission.DecodeConfiguration(json.RawMessage(`{"default_rate_bps":0,"channel_rates":{},"currency":"IRR","extra":1}`))
	require.Error(t, err)

	_, err = merchantcommission.DecodeConfiguration(json.RawMessage(`{"default_rate_bps":10001,"channel_rates":{},"currency":"IRR"}`))
	require.Error(t, err)

	_, err = merchantcommission.DecodeConfiguration(json.RawMessage(`{"default_rate_bps":0,"channel_rates":{"kiosk":0},"currency":"IRR"}`))
	require.Error(t, err)

	_, err = merchantcommission.DecodeConfiguration(json.RawMessage(`{"default_rate_bps":0,"channel_rates":{},"currency":"USD"}`))
	require.Error(t, err)
}

func TestDecodeConfiguration_AllowsExplicitZero(t *testing.T) {
	t.Parallel()

	cfg, err := merchantcommission.DecodeConfiguration(json.RawMessage(`{
		"default_rate_bps":1000,
		"channel_rates":{"online":0,"pos":800},
		"currency":"IRR"
	}`))
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(1000), cfg.DefaultRateBPS)
	require.Equal(t, model.RateBPS(0), cfg.ChannelRates["online"])
	require.Equal(t, model.RateBPS(800), cfg.ChannelRates["pos"])
}

func TestEvaluate_ChannelOverrideAndDefault(t *testing.T) {
	t.Parallel()

	p, err := merchantcommission.NewConfigured(
		policy.Ref{ID: "sim", Version: "v1"},
		json.RawMessage(`{
			"default_rate_bps":1000,
			"channel_rates":{"online":0,"pos":800},
			"currency":"IRR"
		}`),
	)
	require.NoError(t, err)

	online, err := p.Evaluate(model.OnlinePurchaseChannel)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(0), online.RateBPS)
	require.False(t, online.UsedDefault)

	pos, err := p.Evaluate(model.POSPurchaseChannel)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(800), pos.RateBPS)

	link, err := p.Evaluate(model.PaymentLinkPurchaseChannel)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(1000), link.RateBPS)
	require.True(t, link.UsedDefault)

	fee, err := model.ApplyBPS(100_000_000, link.RateBPS)
	require.NoError(t, err)
	require.Equal(t, uint64(10_000_000), fee)
}

func TestFamily_Validate(t *testing.T) {
	t.Parallel()

	f := merchantcommission.Family()
	require.Equal(t, merchantcommission.FamilyCode, f.Code)
	require.NoError(t, f.Validate(json.RawMessage(`{"default_rate_bps":0,"channel_rates":{},"currency":"IRR"}`)))
	require.Error(t, f.Validate(json.RawMessage(`{}`)))
}
