package noop

import (
	"context"
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/stretchr/testify/require"
)

func TestNoopCannotConfirmCancellation(t *testing.T) {
	client := New()
	a, err := client.ApplyFinancingCancellation(context.Background(), contractcancellation.FinancingCancellationCommand{})
	require.ErrorIs(t, err, contractcancellation.ErrNotSupported)
	require.Empty(t, a)
	b, err := client.GetFinancingCancellationStatus(context.Background(), contractcancellation.FinancingCancellationCommand{})
	require.ErrorIs(t, err, contractcancellation.ErrNotSupported)
	require.Empty(t, b)
}
