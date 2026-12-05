package contractuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

// wireManagedPolicies satisfies the mandatory Runtime requirement with an
// explicit fixture. These tests resolve only compiled (non-UUID) checkout identities, which go through the explicit legacy registry.
func wireManagedPolicies(t *testing.T, uc *UseCase, clk clock.Clock) {
	t.Helper()

	require.NoError(t, uc.WithManagedPolicies(managedpolicyfixture.NewRuntime(t, clk)))
}
