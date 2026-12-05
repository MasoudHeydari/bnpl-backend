package policymanagementuc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestHistoricalCheckout_CompiledIdentityRequiresExplicitRegistry(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))
	ref := catalog.DefaultRef()

	_, err := runtime.HistoricalCheckout(context.Background(), mock.NewTx(t), nil, ref)
	require.Error(t, err)

	registry, err := catalog.NewRegistry()
	require.NoError(t, err)

	selected, err := runtime.HistoricalCheckout(context.Background(), mock.NewTx(t), registry, ref)
	require.NoError(t, err)
	require.Equal(t, ref, selected.Ref())
}

func TestHistoricalCheckout_ManagedUUIDNeverFallsBackToCompiledRegistry(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	registry, err := catalog.NewRegistry()
	require.NoError(t, err)

	// A managed identity that was never published must fail, even though a
	// compiled registry is available.
	_, err = runtime.HistoricalCheckout(
		context.Background(),
		mock.NewTx(t),
		registry,
		policy.Ref{ID: uuid.NewString(), Version: "1"},
	)
	require.Error(t, err)
}

func TestHistoricalCollections_CompiledIdentityRequiresExplicitRegistry(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	_, err := runtime.HistoricalCollections(context.Background(), mock.NewTx(t), nil, "collections_default", "v3", time.UTC)
	require.Error(t, err)
}

func TestCurrentCheckout_UnconfiguredRuntimeFailsClosed(t *testing.T) {
	t.Parallel()

	runtime := managedpolicyfixture.NewRuntime(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	_, err := runtime.CurrentCheckout(
		context.Background(),
		mock.NewTx(t),
		model.PayInInstallmentsCreditKind,
		model.IRRCurrency,
		1_000,
		model.CreditOwnerID{},
		model.MerchantProfileID{},
	)
	require.Error(t, err)
}

func TestRecordEvidence_CompiledPolicyIdentityWritesNothing(t *testing.T) {
	t.Parallel()

	runtime, store := managedpolicyfixture.NewRuntimeWithStore(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	err := runtime.RecordEvidence(
		context.Background(),
		mock.NewTx(t),
		model.Decision{ID: model.DecisionID(uuid.New()), PolicyID: "checkout_contract_approval", PolicyVersion: "v1", ReasonCodes: []string{"OK"}},
		"checkout",
		map[string]any{},
		time.Now().UTC(),
	)
	require.NoError(t, err)
	require.Empty(t, store.Reasons())
}

func TestRecordEvidence_ManagedPolicyIdentityIsRecorded(t *testing.T) {
	t.Parallel()

	runtime, store := managedpolicyfixture.NewRuntimeWithStore(t, adapterclock.NewFixed(time.Now().UTC(), time.UTC))

	err := runtime.RecordEvidence(
		context.Background(),
		mock.NewTx(t),
		model.Decision{ID: model.DecisionID(uuid.New()), PolicyID: uuid.NewString(), PolicyVersion: "1", ReasonCodes: []string{"OK"}},
		"checkout",
		map[string]any{},
		time.Now().UTC(),
	)
	require.NoError(t, err)
	require.Len(t, store.Reasons(), 1)
}
