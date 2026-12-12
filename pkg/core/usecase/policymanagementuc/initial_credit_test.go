package policymanagementuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	initialcreditlimitv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v1"
)

func newInitialCreditRuntime(t *testing.T) *Runtime {
	t.Helper()

	registry, err := dynamicpolicy.NewRegistry(initialcreditlimit.Family())
	require.NoError(t, err)

	runtime, err := NewRuntime(
		stubPolicies{},
		registry,
		adapterclock.NewFixed(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), nil),
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
	require.NoError(t, err)

	return runtime
}

func TestHistoricalInitialCreditLegacyRequiresExplicitRegistry(t *testing.T) {
	runtime := newInitialCreditRuntime(t)
	compiled := initialcreditlimitv1.New()

	_, err := runtime.HistoricalInitialCredit(context.Background(), nil, nil, compiled.Ref())
	require.ErrorContains(t, err, "legacy initial credit registry is required")

	legacy, err := initialcreditlimit.NewRegistry(compiled)
	require.NoError(t, err)

	selected, err := runtime.HistoricalInitialCredit(context.Background(), nil, legacy, compiled.Ref())
	require.NoError(t, err)
	require.Equal(t, compiled.Ref(), selected.Ref())

	_, err = runtime.HistoricalInitialCredit(context.Background(), nil, legacy, policy.Ref{ID: "unknown", Version: "v9"})
	require.ErrorIs(t, err, initialcreditlimit.ErrPolicyNotFound)
}

func TestReadInitialCreditLegacyDoesNotUsePool(t *testing.T) {
	runtime := newInitialCreditRuntime(t)
	compiled := initialcreditlimitv1.New()

	legacy, err := initialcreditlimit.NewRegistry(compiled)
	require.NoError(t, err)

	// A nil pool would panic if a legacy identity attempted to lease a connection.
	selected, err := runtime.ReadInitialCredit(context.Background(), nil, legacy, compiled.Ref())
	require.NoError(t, err)
	require.Equal(t, compiled.Ref(), selected.Ref())
}
