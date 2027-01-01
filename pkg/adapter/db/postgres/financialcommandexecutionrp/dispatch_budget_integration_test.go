//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestFinancialCommandDispatchBudgetPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	req := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_settlement.request",
		Intent: map[string]string{"source_id": uuid.NewString()},
		Policy: commandreceipt.ReplayExactIdempotent,
		Clock:  adapterclock.NewFixed(now, time.UTC), Lease: time.Second, MaxDispatches: 8,
	}
	var calls atomic.Int32
	fail := func(context.Context) (map[string]string, error) {
		calls.Add(1)
		return nil, context.DeadlineExceeded
	}
	// A binding rollback cannot consume an authorization.
	unbound := req
	bindErr := errors.New("dispatch binding rejected")
	unbound.BindDispatch = func(context.Context, repo.Tx) error { return bindErr }
	_, err := commandreceipt.RunExclusive(ctx, pool, store, unbound, fail)
	require.ErrorIs(t, err, bindErr)
	require.Zero(t, calls.Load())
	for i := 0; i < 7; i++ {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, req, fail)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
	}

	// Spend the eighth allowance under one process, leave its actual
	// response pending, and test a different pool before/after lease expiry.
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
			calls.Add(1)
			close(started)
			<-release
			return map[string]string{"payout_id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
		})
		done <- err
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	<-started
	_, err = commandreceipt.RunExclusive(ctx, observer, store, req, fail)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	req.Clock = adapterclock.NewFixed(now.Add(2*time.Second), time.UTC)
	_, err = commandreceipt.RunExclusive(ctx, observer, store, req, fail)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
	stored := loadExecution(t, ctx, observer, store, req.CommandID)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)
	require.Empty(t, stored.Result)
	require.Empty(t, stored.ConflictEvidence)
	var history map[string]uuid.UUID
	require.NoError(t, json.Unmarshal(stored.DispatchTokens, &history))
	require.Len(t, history, 8)
	require.EqualValues(t, 8, calls.Load())

	// The authenticated late eighth response still resolves this exact
	// command. No ninth external call may occur, even on a new process.
	close(release)
	require.NoError(t, <-done)
	result, err := commandreceipt.RunExclusive(ctx, observer, store, req, fail)
	require.NoError(t, err)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", result["payout_id"])
	require.EqualValues(t, 8, calls.Load())
	require.Equal(t, repo.FinancialCommandSucceeded, loadExecution(t, ctx, observer, store, req.CommandID).Status)
	// A conflicting authenticated late result is still retained, never
	// allowed to reopen budget or replace the accepted financial result.
	lateErr := observeExecution(ctx, observer, store, req.CommandID, claimedLease{generation: 7, token: history["7"]}, json.RawMessage(`{"payout_id":"5136857c-806c-514d-80ed-1f46efb3290f"}`), nil, now.Add(3*time.Second))
	require.Error(t, lateErr)
	conflicted := loadExecution(t, ctx, observer, store, req.CommandID)
	require.True(t, conflicted.HasFinancialConflict())
	require.Contains(t, string(conflicted.ConflictEvidence), "5136857c-806c-514d-80ed-1f46efb3290f")
	_, err = commandreceipt.RunExclusive(ctx, observer, store, req, fail)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.EqualValues(t, 8, calls.Load())
}

func TestFinancialCommandFinalDispatchRetainsPartialEvidencePostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	req := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_settlement.request",
		Intent: map[string]string{"source_id": uuid.NewString()},
		Policy: commandreceipt.ReplayExactIdempotent,
		Clock:  adapterclock.NewFixed(time.Now().UTC(), time.UTC), MaxDispatches: 8,
	}
	var calls int
	send := func(context.Context) (map[string]string, error) {
		calls++
		return map[string]string{"payout_id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, context.DeadlineExceeded
	}
	evidence := func(result map[string]string) map[string]any {
		return map[string]any{"payout_id": result["payout_id"]}
	}
	for i := 1; i <= 8; i++ {
		_, err := commandreceipt.RunExclusiveWithEvidence(ctx, pool, store, req, send, evidence)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		if i == 8 {
			require.ErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
		}
	}
	stored := loadExecution(t, ctx, pool, store, req.CommandID)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)
	require.Nil(t, stored.LeaseToken)
	require.Empty(t, stored.Result)
	require.JSONEq(t, `{"payout_id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`, string(stored.Evidence))
	_, err := commandreceipt.RunExclusiveWithEvidence(ctx, pool, store, req, send, evidence)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
	require.Equal(t, 8, calls)
}

func TestFinancialCommandCanceledFinalAuthorizationPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	req := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_settlement.request", Intent: map[string]string{"source_id": uuid.NewString()},
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Now().UTC(), time.UTC), MaxDispatches: 8,
	}
	var calls int
	for range 7 {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (string, error) { calls++; return "", context.DeadlineExceeded })
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
	cancelled, cancel := context.WithCancel(ctx)
	_, err := commandreceipt.RunExclusive(cancelled, pool, store, req, func(c context.Context) (string, error) {
		calls++
		cancel()
		return "", c.Err()
	})
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
	row := loadExecution(t, ctx, pool, store, req.CommandID)
	require.Equal(t, repo.FinancialCommandUnresolved, row.Status)
	_, err = commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (string, error) { calls++; return "", nil })
	require.ErrorIs(t, err, commandreceipt.ErrFinancialDispatchBudgetExhausted)
	require.Equal(t, 8, calls)
}
