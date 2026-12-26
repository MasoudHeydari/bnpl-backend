//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const prerequisiteOperation = "financial_test.prerequisite"

func prerequisiteGuard(id uuid.UUID, identity string) commandreceipt.ExecutionPrerequisite {
	return commandreceipt.ExecutionPrerequisite{
		CommandID: id, Operation: prerequisiteOperation,
		Validate: func(row repo.FinancialCommandExecution) error {
			var input map[string]string
			err := json.Unmarshal(row.ImmutableInput, &input)
			if err != nil {
				return err
			}

			var result map[string]string
			err = json.Unmarshal(row.Result, &result)
			if err != nil {
				return err
			}

			if input["identity"] != identity || result["identity"] != identity {
				return cerr.IdempotencyConflict(nil)
			}

			return nil
		},
	}
}

// beforeLockStore pauses immediately before acquiring the specified prerequisite
// row lock. Other transactions use an independent pool and real repository.
type beforeLockStore struct {
	repo.FinancialCommandExecutions
	id      uuid.UUID
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *beforeLockStore) Lock(ctx context.Context, tx repo.Tx, id uuid.UUID) (repo.FinancialCommandExecution, error) {
	if id == s.id {
		s.once.Do(func() {
			close(s.entered)
			<-s.release
		})
	}

	return s.FinancialCommandExecutions.Lock(ctx, tx, id)
}

func TestFinancialCommandExecutionOrderedPrerequisitesPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	leases := make([]claimedLease, 2)
	for i, id := range ids {
		identity := id.String()
		ensureExecution(t, ctx, pool, store, id, prerequisiteOperation, map[string]string{"identity": identity}, now)
		leases[i] = claimExecution(t, ctx, pool, store, id, now, time.Second)
		result, err := json.Marshal(map[string]string{"identity": identity})
		require.NoError(t, err)
		require.NoError(t, observeExecution(ctx, pool, store, id, leases[i], result, nil, now))
	}

	guards := []commandreceipt.ExecutionPrerequisite{
		prerequisiteGuard(ids[0], ids[0].String()),
		prerequisiteGuard(ids[1], ids[1].String()),
	}
	makeRequest := func(prerequisites []commandreceipt.ExecutionPrerequisite) commandreceipt.ExecutionRequest {
		id := uuid.New()
		return commandreceipt.ExecutionRequest{
			CommandID: id, Operation: "financial_test.dependent",
			Intent: map[string]string{"identity": id.String()},
			Clock:  adapterclock.NewFixed(now, time.UTC), Policy: commandreceipt.NeverReplayAmbiguous,
			Prerequisites: prerequisites,
		}
	}
	var calls atomic.Int32
	send := func(context.Context) (map[string]string, error) {
		calls.Add(1)
		return map[string]string{"id": uuid.NewString()}, nil
	}

	// Invalid dependency sets must fail before claiming or dispatching.
	for _, tc := range []struct {
		name   string
		guards []commandreceipt.ExecutionPrerequisite
		code   cerr.Code
	}{
		{"missing", []commandreceipt.ExecutionPrerequisite{prerequisiteGuard(uuid.New(), "missing")}, cerr.CodeResourceNotFound},
		{"wrong_operation", []commandreceipt.ExecutionPrerequisite{{CommandID: ids[0], Operation: "other", Validate: guards[0].Validate}}, cerr.CodeIdempotencyConflict},
		{"unrelated_sale", []commandreceipt.ExecutionPrerequisite{prerequisiteGuard(ids[0], ids[1].String())}, cerr.CodeIdempotencyConflict},
		{"duplicate", []commandreceipt.ExecutionPrerequisite{guards[0], guards[0]}, cerr.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := makeRequest(tc.guards)
			_, err := commandreceipt.RunExclusive(ctx, pool, store, req, send)
			require.True(t, cerr.IsCode(err, tc.code), "%v", err)
			require.Zero(t, calls.Load())
		})
	}

	pending := uuid.New()
	ensureExecution(t, ctx, pool, store, pending, prerequisiteOperation, map[string]string{"identity": pending.String()}, now)
	reqPending := makeRequest([]commandreceipt.ExecutionPrerequisite{prerequisiteGuard(pending, pending.String())})
	_, err := commandreceipt.RunExclusive(ctx, pool, store, reqPending, send)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	self := makeRequest(nil)
	self.Prerequisites = []commandreceipt.ExecutionPrerequisite{prerequisiteGuard(self.CommandID, "self")}
	_, err = commandreceipt.RunExclusive(ctx, pool, store, self, send)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)
	require.Zero(t, calls.Load())

	// Simultaneous callers supply opposite order. The repository takes real row
	// locks in UUID order, including the target, so the calls complete without
	// deadlock and cannot dispatch twice for the same command identity.
	request := makeRequest(guards)
	reversed := request
	reversed.Prerequisites = []commandreceipt.ExecutionPrerequisite{guards[1], guards[0]}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, request, func(context.Context) (map[string]string, error) {
			calls.Add(1)
			close(started)
			<-release
			return map[string]string{"id": "accepted"}, nil
		})
		done <- err
	}()
	<-started
	_, err = commandreceipt.RunExclusive(ctx, observer, store, reversed, send)
	close(release)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	require.NoError(t, <-done)
	require.EqualValues(t, 1, calls.Load())

	// Two distinct commands also share the same prerequisite rows. Both can
	// claim despite reversed incoming order. A barrier starts the connections
	// together; no timing assumptions determine the expected result.
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, call := range []struct {
		conn repo.Pool
		req  commandreceipt.ExecutionRequest
	}{
		{pool, makeRequest(guards)},
		{observer, makeRequest([]commandreceipt.ExecutionPrerequisite{guards[1], guards[0]})},
	} {
		go func() {
			<-start
			_, err := commandreceipt.RunExclusive(ctx, call.conn, store, call.req, send)
			results <- err
		}()
	}
	close(start)
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	require.EqualValues(t, 3, calls.Load())

	// Also persist a genuinely dispatched, expired dependent lease while its
	// prerequisite is healthy. The conflicted dependency must prevent even
	// an exact-replay-capable operation from taking another generation.
	expired := makeRequest([]commandreceipt.ExecutionPrerequisite{guards[1]})
	expired.Policy = commandreceipt.ReplayExactIdempotent
	ensureExecution(
		t,
		ctx,
		pool,
		store,
		expired.CommandID,
		expired.Operation,
		expired.Intent.(map[string]string),
		now,
	)
	originalLease := claimExecution(t, ctx, pool, store, expired.CommandID, now, time.Second)
	expired.Clock = adapterclock.NewFixed(now.Add(time.Hour), time.UTC)

	// Hold the first lock and stop before the second. Commit a contradiction
	// on that second prerequisite from the other connection before final Claim.
	block := &beforeLockStore{FinancialCommandExecutions: store, id: ids[1], entered: make(chan struct{}), release: make(chan struct{})}
	preClaim := makeRequest(guards)
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, block, preClaim, send)
		done <- err
	}()
	<-block.entered
	err = observeExecution(ctx, observer, store, ids[1], leases[1], json.RawMessage(`{"identity":"contradiction"}`), nil, now)
	close(block.release)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.ErrorIs(t, <-done, commandreceipt.ErrFinancialEvidenceConflict)
	require.EqualValues(t, 3, calls.Load())
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := store.Lock(ctx, tx, preClaim.CommandID)
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	// A persisted prior success is not a new dispatch authorization. Restart
	// and expired lease do not alter the conflicted prerequisite.
	_, err = commandreceipt.RunExclusive(ctx, observer, financialcommandexecutionrp.New(), request, send)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.EqualValues(t, 3, calls.Load())

	_, err = commandreceipt.RunExclusive(ctx, observer, store, expired, send)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	held := loadExecution(t, ctx, observer, store, expired.CommandID)
	require.Equal(t, originalLease.generation, held.Generation)
	require.Equal(t, originalLease.token, *held.LeaseToken)
	require.EqualValues(t, 3, calls.Load())

	// The first dependency remains healthy: the new request claims before
	// its conflict, allowing its authoritative late result to be reconciled.
	late := makeRequest([]commandreceipt.ExecutionPrerequisite{guards[0]})
	lateStarted, lateRelease := make(chan struct{}), make(chan struct{})
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, late, func(context.Context) (map[string]string, error) {
			calls.Add(1)
			close(lateStarted)
			<-lateRelease
			return map[string]string{"id": "late-accepted"}, nil
		})
		done <- err
	}()
	<-lateStarted
	err = observeExecution(ctx, observer, store, ids[0], leases[0], json.RawMessage(`{"identity":"contradiction"}`), nil, now)
	close(lateRelease)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.NoError(t, <-done)
	stored := loadExecution(t, ctx, observer, store, late.CommandID)
	require.Equal(t, repo.FinancialCommandSucceeded, stored.Status)
	require.JSONEq(t, `{"id":"late-accepted"}`, string(stored.Result))
	require.EqualValues(t, 1, stored.Generation)
	late.Clock = adapterclock.NewFixed(now.Add(time.Hour), time.UTC)
	_, err = commandreceipt.RunExclusive(ctx, observer, store, late, send)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.EqualValues(t, 4, calls.Load())
}
