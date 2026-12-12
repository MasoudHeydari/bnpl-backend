package policymanagementuc_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestNewRuntimeRequiresHistoricalCheckoutRepositories(t *testing.T) {
	t.Parallel()

	registry, err := dynamicpolicy.NewRegistry(configured.Family())
	require.NoError(t, err)

	store := managedpolicyfixture.NewStore()
	clk := adapterclock.NewFixed(time.Unix(0, 0), time.UTC)
	allocations := checkoutdecisionallocationrp.New()
	plans := financingplanrp.New()
	var nilAllocations *checkoutdecisionallocationrp.Repo
	var nilPlans *financingplanrp.Repo

	for _, tt := range []struct {
		name        string
		allocations repo.CheckoutDecisionAllocation
		plans       repo.FinancingPlan
		wantError   string
	}{
		{name: "missing allocation reader", plans: plans, wantError: "checkout decision allocation repository is required"},
		{name: "typed nil allocation reader", allocations: nilAllocations, plans: plans, wantError: "checkout decision allocation repository is required"},
		{name: "missing financing plan reader", allocations: allocations, wantError: "financing plan repository is required"},
		{name: "typed nil financing plan reader", allocations: allocations, plans: nilPlans, wantError: "financing plan repository is required"},
		{name: "valid runtime", allocations: allocations, plans: plans},
	} {
		t.Run(tt.name, func(t *testing.T) {
			runtime, err := policymanagementuc.NewRuntime(
				store,
				registry,
				clk,
				tt.allocations,
				tt.plans,
			)
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
				require.Nil(t, runtime)
				return
			}

			require.NoError(t, err)
			require.NoError(t, runtime.Validate())
		})
	}
}

func TestRuntimeValidateRejectsUninitializedRuntime(t *testing.T) {
	t.Parallel()

	var absent *policymanagementuc.Runtime
	require.ErrorContains(t, absent.Validate(), "managed policy runtime is required")
	require.Error(t, (&policymanagementuc.Runtime{}).Validate())
}
