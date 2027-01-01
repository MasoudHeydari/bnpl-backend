package model_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestApplyBPS(t *testing.T) {
	t.Parallel()

	got, err := model.ApplyBPS(100_000_000, 1000) // 10%
	require.NoError(t, err)
	require.Equal(t, uint64(10_000_000), got)

	got, err = model.ApplyBPS(100, 1) // 0.01% of 100 -> 0.01 rounds to 0 with half-up? 100*1+5000=5100/10000=0
	require.NoError(t, err)
	require.Equal(t, uint64(0), got)

	got, err = model.ApplyBPS(10_000, 1) // 1 bps of 10000 = 1
	require.NoError(t, err)
	require.Equal(t, uint64(1), got)

	got, err = model.ApplyBPS(5, 1000) // 10% of 5 = 0.5 -> rounds to 1
	require.NoError(t, err)
	require.Equal(t, uint64(1), got)

	_, err = model.ApplyBPS(1, 10_001)
	require.Error(t, err)

	got, err = model.ApplyBPS(100, 0)
	require.NoError(t, err)
	require.Equal(t, uint64(0), got)
}

func TestApplyBPS_ExampleCommission(t *testing.T) {
	t.Parallel()

	gross := uint64(100_000_000)
	commission, err := model.ApplyBPS(gross, 1000)
	require.NoError(t, err)
	require.Equal(t, uint64(10_000_000), commission)

	net, err := model.SubtractAmountMinor(gross, commission)
	require.NoError(t, err)
	require.Equal(t, uint64(90_000_000), net)
}

func TestAllocateByShareBPS_FloorRemainderToLast(t *testing.T) {
	t.Parallel()

	parts, err := model.AllocateByShareBPS(100, []model.RateBPS{3333, 3333, 3334})
	require.NoError(t, err)
	require.Equal(t, []uint64{33, 33, 34}, parts)

	sum, err := model.SumAmountMinor(parts...)
	require.NoError(t, err)
	require.Equal(t, uint64(100), sum)

	_, err = model.AllocateByShareBPS(100, []model.RateBPS{5000, 4000})
	require.Error(t, err)

	_, err = model.AllocateByShareBPS(100, nil)
	require.Error(t, err)
}
