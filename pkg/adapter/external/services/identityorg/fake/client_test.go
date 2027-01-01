//go:build development

package fake

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSampleOrganizationIsDescriptorValidated(t *testing.T) {
	t.Parallel()

	client, err := New("../../../../../../configs/fakes/identityorg.yaml")
	require.NoError(t, err)
	id, err := model.ParseExternalOrganizationID("9750022e-c104-4d85-8fd1-9e693ae2d035")
	require.NoError(t, err)
	result, err := client.GetOrganization(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, id, result.ExternalID)
	require.Equal(t, identityorg.StatusActive, result.Status)
}
