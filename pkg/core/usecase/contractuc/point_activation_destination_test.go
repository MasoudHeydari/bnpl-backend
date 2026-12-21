package contractuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPointContractCannotRetargetPublishedDestination(t *testing.T) {
	pinned := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{1}, Version: 2, ObservedAt: time.Unix(1, 0).UTC(),
	}
	observed := pinned
	observed.ObservedAt = observed.ObservedAt.Add(time.Second)
	require.True(t, pointActivationDestinationMatches(&pinned, observed))

	observed.Version++
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
	require.True(t, pointActivationDestinationMatches(nil, observed), "shadow preparation has no active publication")
	observed = pinned
	observed.ID = model.ExternalSettlementDestinationID{2}
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
	observed = pinned
	observed.ObservedAt = observed.ObservedAt.Add(-time.Nanosecond)
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
}
