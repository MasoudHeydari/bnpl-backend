package contractuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

// testManagedPolicies satisfies the mandatory Runtime requirement with an
// explicit fixture. These tests resolve only compiled (non-UUID) checkout identities, which go through the explicit legacy registry.
func testManagedPolicies(t *testing.T, clk clock.Clock) *policymanagementuc.Runtime {
	t.Helper()

	return managedpolicyfixture.NewRuntime(t, clk)
}
