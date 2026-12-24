//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func runtimePool(t *testing.T) (context.Context, *postgres.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run against a disposable PostgreSQL runtime fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.ConnConfig.Host)
	require.True(t, cfg.ConnConfig.Host == "localhost" || ip != nil && ip.IsLoopback(), "only a local disposable PostgreSQL test server is permitted")
	require.Equal(t, "bnpl", cfg.ConnConfig.User, "exercise production-style limited runtime grants")
	cfg.MaxConns = 8

	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	return ctx, pool
}

func TestFinancialCommandExecutionConcurrentClaimPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	req := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": uuid.NewString()}, Policy: commandreceipt.ReplayExactIdempotent,
		Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}

	var sends atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
			sends.Add(1)
			close(started)
			<-release
			return map[string]string{"id": "ent-1"}, nil
		})
		done <- err
	}()
	<-started
	observer := secondRuntimePool(t, ctx)
	_, err := commandreceipt.RunExclusive(ctx, observer, store, req, func(context.Context) (map[string]string, error) {
		t.Error("active lease must not resend")
		return nil, nil
	})
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	close(release)
	require.NoError(t, <-done)
	require.EqualValues(t, 1, sends.Load())

	replayed, err := commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
		t.Fatal("persisted receipt must not resend")
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, "ent-1", replayed["id"])
}

func TestFinancialCommandExecutionFingerprintConflictPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	_, err := commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "a"}, Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC),
	}, func(context.Context) (map[string]string, error) { return map[string]string{"id": "ent-1"}, nil })
	require.NoError(t, err)

	_, err = commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "b"}, Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC),
	}, func(context.Context) (map[string]string, error) { return map[string]string{"id": "ent-2"}, nil })
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestFinancialCommandExecutionStaleResultRejectedPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	fingerprint, err := commandreceipt.Fingerprint(map[string]string{"source_id": "c1"})
	require.NoError(t, err)
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
				CommandID: id, Operation: "merchant_entitlement.record", Fingerprint: fingerprint,
				ImmutableInput: json.RawMessage(`{"source_id":"c1"}`), CreatedAt: now,
			})
			if err != nil {
				return err
			}

			return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"ent-1"}`), now)
		})
	}))

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"ent-2"}`), now)
		})
	})
	require.Error(t, err)
}

func secondRuntimePool(t *testing.T, ctx context.Context) *postgres.Pool {
	t.Helper()

	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.ConnConfig.Host)
	require.True(t, cfg.ConnConfig.Host == "localhost" || ip != nil && ip.IsLoopback(), "only a local disposable PostgreSQL test server is permitted")
	require.Equal(t, "bnpl", cfg.ConnConfig.User, "exercise production-style limited runtime grants")
	cfg.MaxConns = 4
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	return pool
}

func loadExecution(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
) repo.FinancialCommandExecution {
	t.Helper()

	var stored repo.FinancialCommandExecution
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := store.Lock(ctx, tx, id)
			if err != nil {
				return err
			}

			stored = row
			return nil
		})
	}))
	return stored
}

func seedDispatchingExecution(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	operation string,
	intent map[string]string,
	now time.Time,
	lease time.Duration,
) {
	t.Helper()

	fingerprint, err := commandreceipt.Fingerprint(intent)
	require.NoError(t, err)
	raw, err := json.Marshal(intent)
	require.NoError(t, err)
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, ensureErr := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
				CommandID: id, Operation: operation, Fingerprint: fingerprint,
				ImmutableInput: raw, CreatedAt: now,
			})
			if ensureErr != nil {
				return ensureErr
			}

			claimed, owned, claimErr := store.Claim(ctx, tx, id, uuid.New(), now, lease)
			if claimErr != nil {
				return claimErr
			}

			if !owned {
				return cerr.Conflict(fmt.Errorf("seed claim failed"))
			}

			return store.MarkDispatching(ctx, tx, id, claimed.Generation, *claimed.LeaseToken, now)
		})
	}))
}

func TestFinancialCommandExecutionExpiredDispatchPersistsUnresolvedPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC().Add(-2 * time.Second)
	intent := map[string]string{"request_id": uuid.NewString()}
	seedDispatchingExecution(t, ctx, pool, store, id, "point_settlement.request", intent, now, time.Second)

	var sends atomic.Int32
	_, err := commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request", Intent: intent,
		Policy: commandreceipt.NeverReplayAmbiguous, Clock: adapterclock.NewSystem(time.UTC, time.UTC), Lease: time.Second,
	}, func(context.Context) (map[string]string, error) {
		sends.Add(1)
		return map[string]string{"id": "accepted"}, nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.EqualValues(t, 0, sends.Load())

	stored := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)

	_, err = commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request", Intent: intent,
		Policy: commandreceipt.NeverReplayAmbiguous, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}, func(context.Context) (map[string]string, error) {
		sends.Add(1)
		return map[string]string{"id": "accepted"}, nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.EqualValues(t, 0, sends.Load())
	require.Equal(t, repo.FinancialCommandUnresolved, loadExecution(t, ctx, observer, store, id).Status)
}

func TestFinancialCommandExecutionUnresolvedRollbackOnDatabaseFailurePostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC().Add(-2 * time.Second)
	intent := map[string]string{"request_id": uuid.NewString()}
	seedDispatchingExecution(t, ctx, pool, store, id, "point_settlement.request", intent, now, time.Second)

	failing := failingUnresolvedStore{FinancialCommandExecutions: store}
	_, err := commandreceipt.RunExclusive(ctx, pool, failing, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request", Intent: intent,
		Policy: commandreceipt.NeverReplayAmbiguous, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}, func(context.Context) (map[string]string, error) {
		t.Fatal("database failure must not resend")
		return nil, nil
	})
	require.Error(t, err)
	require.Equal(t, repo.FinancialCommandDispatching, loadExecution(t, ctx, pool, store, id).Status)
}

func TestFinancialCommandExecutionConcurrentSuccessIsNotOverwrittenPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC().Add(-2 * time.Second)
	intent := map[string]string{"request_id": uuid.NewString()}
	seedDispatchingExecution(t, ctx, pool, store, id, "point_settlement.request", intent, now, time.Second)

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	var runErr error
	var succeedErr error
	var got map[string]string
	go func() {
		defer wg.Done()
		<-start
		got, runErr = commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
			CommandID: id, Operation: "point_settlement.request", Intent: intent,
			Policy: commandreceipt.NeverReplayAmbiguous, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
		}, func(context.Context) (map[string]string, error) {
			return nil, fmt.Errorf("expired ambiguous dispatch must not resend")
		})
	}()
	go func() {
		defer wg.Done()
		<-start
		succeedErr = observer.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"accepted"}`), time.Now().UTC())
			})
		})
	}()
	close(start)
	wg.Wait()
	require.NoError(t, succeedErr)

	stored := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandSucceeded, stored.Status)
	require.JSONEq(t, `{"id":"accepted"}`, string(stored.Result))
	if runErr == nil {
		require.Equal(t, "accepted", got["id"])
	} else {
		require.True(t, cerr.IsCode(runErr, cerr.CodeServiceUnavailable), "%v", runErr)
	}

	replayed, err := commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request", Intent: intent,
		Policy: commandreceipt.NeverReplayAmbiguous, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}, func(context.Context) (map[string]string, error) {
		t.Fatal("persisted success must not resend")
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, "accepted", replayed["id"])
}

type failingUnresolvedStore struct {
	repo.FinancialCommandExecutions
}

func (s failingUnresolvedStore) MarkUnresolved(context.Context, repo.Tx, uuid.UUID, int64, *uuid.UUID, time.Time) error {
	return cerr.InternalError(fmt.Errorf("forced unresolved persistence failure"))
}

type claimedLease struct {
	generation int64
	token      uuid.UUID
}

func claimExecution(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	now time.Time,
	lease time.Duration,
) claimedLease {
	t.Helper()

	var claimed claimedLease
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, owned, err := store.Claim(ctx, tx, id, uuid.New(), now, lease)
			if err != nil {
				return err
			}

			if !owned {
				return cerr.Conflict(fmt.Errorf("claim failed"))
			}

			if err := store.MarkDispatching(ctx, tx, id, row.Generation, *row.LeaseToken, now); err != nil {
				return err
			}

			claimed = claimedLease{generation: row.Generation, token: *row.LeaseToken}
			return nil
		})
	}))
	return claimed
}

func ensureExecution(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	operation string,
	intent map[string]string,
	now time.Time,
) {
	t.Helper()

	fingerprint, err := commandreceipt.Fingerprint(intent)
	require.NoError(t, err)
	raw, err := json.Marshal(intent)
	require.NoError(t, err)
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, ensureErr := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
				CommandID: id, Operation: operation, Fingerprint: fingerprint,
				ImmutableInput: raw, CreatedAt: now,
			})
			return ensureErr
		})
	}))
}

func TestFinancialCommandExecutionLeaseFencingPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"request_id": uuid.NewString()}
	ensureExecution(t, ctx, pool, store, id, "point_settlement.request", intent, now)

	workerA := claimExecution(t, ctx, pool, store, id, now, 2*time.Second)
	require.EqualValues(t, 1, workerA.generation)

	var blocked bool
	require.NoError(t, observer.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, owned, err := store.Claim(ctx, tx, id, uuid.New(), now.Add(500*time.Millisecond), 2*time.Second)
			blocked = !owned
			return err
		})
	}))
	require.True(t, blocked)

	expiredAt := now.Add(3 * time.Second)
	workerB := claimExecution(t, ctx, observer, store, id, expiredAt, 2*time.Second)
	require.EqualValues(t, 2, workerB.generation)

	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.ReleaseLease(ctx, tx, id, workerA.generation, workerA.token, expiredAt)
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	held := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, workerB.generation, held.Generation)
	require.NotNil(t, held.LeaseToken)
	require.Equal(t, workerB.token, *held.LeaseToken)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			token := workerA.token
			return store.MarkUnresolved(ctx, tx, id, workerA.generation, &token, expiredAt)
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	held = loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandDispatching, held.Status)
	require.Equal(t, workerB.token, *held.LeaseToken)

	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"accepted"}`), expiredAt)
		})
	}))
	succeeded := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandSucceeded, succeeded.Status)
	require.JSONEq(t, `{"id":"accepted"}`, string(succeeded.Result))

	err = observer.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"accepted"}`), expiredAt)
		})
	})
	require.NoError(t, err)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, id, json.RawMessage(`{"id":"other"}`), expiredAt)
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.JSONEq(t, `{"id":"accepted"}`, string(loadExecution(t, ctx, observer, store, id).Result))
}

func TestFinancialCommandExecutionLateSuccessReconcilesPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	intent := map[string]string{"source_id": uuid.NewString()}
	req := commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record", Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewSystem(time.UTC, time.UTC), Lease: 400 * time.Millisecond,
	}

	started := make(chan struct{})
	releaseA := make(chan struct{})
	var sends atomic.Int32
	var workerAErr error
	var workerAGot map[string]string
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		workerAGot, workerAErr = commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
			if sends.Add(1) == 1 {
				close(started)
				<-releaseA
			}

			return map[string]string{"id": "ent-1"}, nil
		})
	}()
	<-started

	time.Sleep(700 * time.Millisecond)
	reqB := req
	gotB, err := commandreceipt.RunExclusive(ctx, observer, store, reqB, func(context.Context) (map[string]string, error) {
		sends.Add(1)
		return map[string]string{"id": "ent-1"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "ent-1", gotB["id"])
	close(releaseA)
	<-doneA
	require.NoError(t, workerAErr)
	require.Equal(t, "ent-1", workerAGot["id"])
	require.EqualValues(t, 2, sends.Load())
	require.Equal(t, repo.FinancialCommandSucceeded, loadExecution(t, ctx, observer, store, id).Status)
}

func TestFinancialCommandExecutionConflictingLateResultPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	intent := map[string]string{"source_id": uuid.NewString()}
	req := commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record", Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewSystem(time.UTC, time.UTC), Lease: 400 * time.Millisecond,
	}

	started := make(chan struct{})
	releaseA := make(chan struct{})
	var workerAErr error
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		_, workerAErr = commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
			close(started)
			<-releaseA
			return map[string]string{"id": "ent-late"}, nil
		})
	}()
	<-started

	time.Sleep(700 * time.Millisecond)
	reqB := req
	gotB, err := commandreceipt.RunExclusive(ctx, observer, store, reqB, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "ent-owner"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "ent-owner", gotB["id"])
	close(releaseA)
	<-doneA
	require.True(t, cerr.IsCode(workerAErr, cerr.CodeConflict), "%v", workerAErr)
	stored := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandSucceeded, stored.Status)
	require.JSONEq(t, `{"id":"ent-owner"}`, string(stored.Result))
}

func TestFinancialCommandExecutionClaimRollbackPreservesOwnershipPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"request_id": uuid.NewString()}
	ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", intent, now)
	workerA := claimExecution(t, ctx, pool, store, id, now, 5*time.Second)

	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if releaseErr := store.ReleaseLease(ctx, tx, id, workerA.generation, workerA.token, now); releaseErr != nil {
				return releaseErr
			}

			return cerr.InternalError(fmt.Errorf("forced claim rollback"))
		})
	})
	require.Error(t, err)
	held := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, workerA.generation, held.Generation)
	require.NotNil(t, held.LeaseToken)
	require.Equal(t, workerA.token, *held.LeaseToken)
	require.Equal(t, repo.FinancialCommandDispatching, held.Status)
}
