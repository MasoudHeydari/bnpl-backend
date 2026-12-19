package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAcceptancePointLocalParticipationTransition(t *testing.T) {
	point := MerchantAcceptancePoint{
		ID:                MerchantAcceptancePointID(uuid.New()),
		MerchantProfileID: MerchantProfileID(uuid.New()),
		Status:            PendingReadinessAcceptancePointStatus,
		SalesChannel:      SalesChannelSnapshot{Status: ActiveSalesChannel},
	}
	now := time.Unix(1770000000, 0)
	actor := SubjectID(uuid.New())
	command := uuid.New()
	suspend, err := point.NewTransition(SuspendedAcceptancePointStatus, actor, command, now)
	require.NoError(t, err)
	require.Equal(t, int64(1), suspend.Revision)
	require.Equal(t, PendingReadinessAcceptancePointStatus, suspend.From)
	require.Equal(t, PendingReadinessAcceptancePointStatus, point.Status)
	require.Equal(t, ActiveSalesChannel, point.SalesChannel.Status)

	point.Status = suspend.To
	point.LifecycleRevision = suspend.Revision
	reopen, err := point.NewTransition(PendingReadinessAcceptancePointStatus, actor, command, now)
	require.NoError(t, err)
	require.Equal(t, int64(2), reopen.Revision)

	_, err = point.NewTransition("active", actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)

	point.Status = TerminatedAcceptancePointStatus
	_, err = point.NewTransition(PendingReadinessAcceptancePointStatus, actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
}
