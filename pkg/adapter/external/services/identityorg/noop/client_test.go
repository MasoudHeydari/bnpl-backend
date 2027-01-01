package noop

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestGetOrganization_DefaultFailsClosed(t *testing.T) {
	t.Parallel()

	_, err := New().GetOrganization(context.Background(), model.ExternalOrganizationID(uuid.New()))
	require.ErrorIs(t, err, identityorg.ErrNotFound)
}
