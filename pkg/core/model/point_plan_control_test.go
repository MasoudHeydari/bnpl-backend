package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPointPlanControlsKeepMerchantAndAdminIndependent(t *testing.T) {
	var state PointPlanControlState
	state, err := state.WithControl(PointPlanMerchantControl, true, 0)
	require.NoError(t, err)
	require.True(t, state.MerchantPaused)
	require.False(t, state.AdminSuspended)
	state, err = state.WithControl(PointPlanAdminControl, true, 1)
	require.NoError(t, err)
	state, err = state.WithControl(PointPlanMerchantControl, false, 2)
	require.NoError(t, err)
	require.True(t, state.Blocked())
	require.False(t, state.MerchantPaused)
	require.True(t, state.AdminSuspended)
	_, err = state.WithControl(PointPlanAdminControl, false, 2)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
	state, err = state.WithControl(PointPlanAdminControl, false, 3)
	require.NoError(t, err)
	require.False(t, state.Blocked())
	unchanged, err := state.WithControl(PointPlanMerchantControl, false, 4)
	require.NoError(t, err)
	require.Equal(t, state, unchanged)
}
