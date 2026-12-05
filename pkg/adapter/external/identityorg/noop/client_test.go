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

func TestGetOrganization_ConfiguredOrganization(t *testing.T) {
	t.Parallel()

	known := model.ExternalOrganizationID(uuid.New())
	client := NewWithOrganizations(identityorg.OrganizationRef{
		ExternalID:  known,
		DisplayName: "Acme",
		Status:      identityorg.StatusActive,
	})

	ref, err := client.GetOrganization(context.Background(), known)
	require.NoError(t, err)
	require.Equal(t, "Acme", ref.DisplayName)

	_, err = client.GetOrganization(context.Background(), model.ExternalOrganizationID(uuid.New()))
	require.ErrorIs(t, err, identityorg.ErrNotFound)
}
