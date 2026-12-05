package repaymentreminderuc_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentreminderuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

// wireManagedPolicies satisfies the mandatory Runtime requirement with an
// explicit fixture seeded with the compiled ordinary reminder windows.
func wireManagedPolicies(t *testing.T, uc *repaymentreminderuc.UseCase, clk adapterclock.Fixed) {
	t.Helper()

	runtime := managedpolicyfixture.NewRuntime(t, clk, managedpolicyfixture.WithReminder())
	require.NoError(t, uc.WithManagedPolicies(runtime))
}
