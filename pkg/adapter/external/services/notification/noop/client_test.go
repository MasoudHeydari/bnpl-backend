package noop

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

func TestDisabledClientDoesNotFabricateResult(t *testing.T) {
	t.Parallel()

	result, err := New().Submit(context.Background(), extnotification.SubmitInput{})
	require.ErrorIs(t, err, extnotification.ErrRejected)
	require.Equal(t, extnotification.SubmitOutput{}, result)
}
