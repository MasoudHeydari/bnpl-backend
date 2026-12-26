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
			return map[string]string{"id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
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
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", replayed["id"])
}

func TestFinancialCommandExecutionFingerprintConflictPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	_, err := commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "a"}, Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC),
	}, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
	})
	require.NoError(t, err)

	_, err = commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "b"}, Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC),
	}, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "2ed6911e-ce0e-5b19-a9c8-4798961ae506"}, nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestFinancialCommandExecutionStaleResultRejectedPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"source_id": "c1"}
	ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", intent, now)
	worker := claimExecution(t, ctx, pool, store, id, now, time.Second)
	require.NoError(t, observeExecution(ctx, pool, store, id, worker, json.RawMessage(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`), nil, now))
	err := observeExecution(ctx, pool, store, id, worker, json.RawMessage(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506"}`), nil, now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.NotEmpty(t, loadExecution(t, ctx, pool, store, id).ConflictEvidence)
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
) claimedLease {
	t.Helper()
	var owner claimedLease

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

			owner = claimedLease{generation: claimed.Generation, token: *claimed.LeaseToken}
			return store.MarkDispatching(ctx, tx, id, claimed.Generation, *claimed.LeaseToken, now)
		})
	}))
	return owner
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
	worker := seedDispatchingExecution(t, ctx, pool, store, id, "point_settlement.request", intent, now, time.Second)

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
		succeedErr = observeExecution(ctx, observer, store, id, worker, json.RawMessage(`{"id":"accepted"}`), nil, time.Now().UTC())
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

	// A stale partial observation must not clear the active generation's lease.
	require.NoError(t, observeExecution(ctx, pool, store, id, workerA, nil, json.RawMessage(`{"id":"accepted"}`), expiredAt))
	held = loadExecution(t, ctx, observer, store, id)
	require.Equal(t, workerB.token, *held.LeaseToken)

	bad := claimedLease{generation: workerA.generation, token: uuid.New()}
	err = observeExecution(ctx, pool, store, id, bad, json.RawMessage(`{"id":"invalid"}`), nil, expiredAt)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	held = loadExecution(t, ctx, observer, store, id)
	require.Equal(t, workerB.token, *held.LeaseToken)

	require.NoError(t, observeExecution(ctx, pool, store, id, workerA, json.RawMessage(`{"id":"accepted"}`), nil, expiredAt))
	succeeded := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandSucceeded, succeeded.Status)
	require.JSONEq(t, `{"id":"accepted"}`, string(succeeded.Result))
	require.Nil(t, succeeded.LeaseToken)

	require.NoError(t, observeExecution(ctx, observer, store, id, workerB, json.RawMessage(`{"id":"accepted"}`), nil, expiredAt))
	err = observeExecution(ctx, pool, store, id, workerB, json.RawMessage(`{"id":"other"}`), nil, expiredAt)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	result := loadExecution(t, ctx, observer, store, id)
	require.JSONEq(t, `{"id":"accepted"}`, string(result.Result))
	require.NotEmpty(t, result.ConflictEvidence)
}

func TestFinancialCommandExecutionLateSuccessReconcilesPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"source_id": uuid.NewString()}
	req := commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record", Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC), Lease: time.Second,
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

			return map[string]string{"id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
		})
	}()
	<-started

	reqB := req
	reqB.Clock = adapterclock.NewFixed(now.Add(2*time.Second), time.UTC)
	gotB, err := commandreceipt.RunExclusive(ctx, observer, store, reqB, func(context.Context) (map[string]string, error) {
		sends.Add(1)
		return map[string]string{"id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", gotB["id"])
	close(releaseA)
	<-doneA
	require.NoError(t, workerAErr)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", workerAGot["id"])
	require.EqualValues(t, 2, sends.Load())
	require.Equal(t, repo.FinancialCommandSucceeded, loadExecution(t, ctx, observer, store, id).Status)
}

func TestFinancialCommandExecutionConflictingLateResultPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"source_id": uuid.NewString()}
	req := commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record", Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now, time.UTC), Lease: time.Second,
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
			return map[string]string{"id": "86164c6e-da61-5391-8dbf-231d165870b8"}, nil
		})
	}()
	<-started

	reqB := req
	reqB.Clock = adapterclock.NewFixed(now.Add(2*time.Second), time.UTC)
	gotB, err := commandreceipt.RunExclusive(ctx, observer, store, reqB, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "5136857c-806c-514d-80ed-1f46efb3290f"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "5136857c-806c-514d-80ed-1f46efb3290f", gotB["id"])
	close(releaseA)
	<-doneA
	require.True(t, cerr.IsCode(workerAErr, cerr.CodeConflict), "%v", workerAErr)
	stored := loadExecution(t, ctx, observer, store, id)
	require.Equal(t, repo.FinancialCommandSucceeded, stored.Status)
	require.JSONEq(t, `{"id":"5136857c-806c-514d-80ed-1f46efb3290f"}`, string(stored.Result))
	_, err = commandreceipt.RunExclusive(ctx, observer, store, reqB, func(context.Context) (map[string]string, error) {
		t.Error("prior success must not bypass conflict")
		return nil, nil
	})
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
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

// observeExecution commits the contradictory evidence before reporting conflict.
func observeExecution(ctx context.Context, pool *postgres.Pool, store repo.FinancialCommandExecutions, id uuid.UUID, lease claimedLease, result, evidence json.RawMessage, now time.Time) error {
	var conflict bool
	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := store.Lock(ctx, tx, id)
			if err != nil {
				return err
			}
			conflict, err = store.ReconcileAuthoritativeResult(ctx, tx, repo.FinancialCommandObservation{
				CommandID: id, Operation: row.Operation, Fingerprint: row.Fingerprint,
				Generation: lease.generation, LeaseToken: lease.token, Result: result, Evidence: evidence,
			}, now)
			return err
		})
	})
	if err != nil {
		return err
	}
	if conflict {
		return cerr.Conflict(fmt.Errorf("conflicting financial command evidence"))
	}
	return nil
}

func TestFinancialCommandExecutionPartialEvidenceJSONBPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	intent := map[string]string{"source_id": uuid.NewString()}
	ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", intent, now)
	a := claimExecution(t, ctx, pool, store, id, now, time.Second)
	require.NoError(t, observeExecution(ctx, pool, store, id, a, nil, json.RawMessage(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8","amount":9007199254740993}`), now))
	partial := loadExecution(t, ctx, observer, store, id)
	require.Empty(t, partial.Result)
	require.JSONEq(t, `{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8","amount":9007199254740993}`, string(partial.Evidence))
	b := claimExecution(t, ctx, observer, store, id, now.Add(time.Second), time.Second)
	err := observeExecution(ctx, observer, store, id, b, json.RawMessage(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506","amount":9007199254740992}`), json.RawMessage(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506","amount":9007199254740992}`), now.Add(time.Second))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	conflicting := loadExecution(t, ctx, pool, store, id)
	require.Empty(t, conflicting.Result)
	require.Contains(t, string(conflicting.Evidence), "9007199254740993")
	require.Contains(t, string(conflicting.ConflictEvidence), "9007199254740992")
	// A new worker cannot claim, even after expiry; an already dispatched
	// worker can still contribute evidence, but cannot resolve the incident.
	req := commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record", Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewFixed(now.Add(2*time.Second), time.UTC),
	}
	_, err = commandreceipt.RunExclusive(ctx, observer, store, req, func(context.Context) (map[string]string, error) {
		t.Error("conflicted command must not send")
		return nil, nil
	})
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	err = observeExecution(ctx, pool, store, id, a, json.RawMessage(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8","amount":9007199254740993}`), json.RawMessage(`{"amount":9007199254740993,"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`), now.Add(2*time.Second))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	final := loadExecution(t, ctx, observer, store, id)
	require.Empty(t, final.Result)
	require.True(t, final.HasFinancialConflict())
	require.Contains(t, string(final.ConflictEvidence), "observation_after_conflict")
	require.Contains(t, string(final.ConflictEvidence), "9007199254740993")
	require.Contains(t, string(final.ConflictEvidence), "9007199254740992")
	require.Equal(t, conflicting.Generation, final.Generation)

	// Exercise the real runtime role, not just repository guards: an update
	// cannot remove the incident or create an additional dispatch generation.
	for _, statement := range []string{
		"UPDATE financial_command_executions SET conflict_evidence = NULL WHERE command_id = $1",
		"UPDATE financial_command_executions SET generation = generation + 1 WHERE command_id = $1",
	} {
		err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				_, err := postgres.MustTx(tx).Exec(ctx, statement, id)
				return err
			})
		})
		require.ErrorContains(t, err, "23514")
	}

	protected := loadExecution(t, ctx, observer, store, id)
	require.JSONEq(t, string(final.ConflictEvidence), string(protected.ConflictEvidence))
	require.Equal(t, final.Generation, protected.Generation)
}

func TestFinancialCommandExecutionIndependentAndCanceledPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	req := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": uuid.NewString()},
		Policy: commandreceipt.ReplayExactIdempotent, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := commandreceipt.RunExclusive(canceled, pool, store, req, func(context.Context) (map[string]string, error) {
		t.Error("canceled caller must not send")
		return nil, nil
	})
	require.ErrorIs(t, err, context.Canceled)

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	callCtx, cancelCall := context.WithCancel(ctx)
	defer cancelCall()
	go func() {
		_, err := commandreceipt.RunExclusive(callCtx, pool, store, req, func(context.Context) (map[string]string, error) {
			close(started)
			<-release
			return map[string]string{"id": "3380f1e4-ed8c-5a43-b897-64f33c7f9dd2"}, nil
		})
		done <- err
	}()
	<-started
	reqB := req
	reqB.CommandID = uuid.New()
	reqB.Intent = map[string]string{"source_id": uuid.NewString()}
	bounded, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	got, err := commandreceipt.RunExclusive(bounded, observer, store, reqB, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "029c2d9f-8068-5663-9b0c-284df6d71ecb"}, nil
	})
	// Always release A even if B fails, so a failed assertion cannot leak it.
	cancelCall()
	close(release)
	require.NoError(t, err)
	require.Equal(t, "029c2d9f-8068-5663-9b0c-284df6d71ecb", got["id"])
	require.NoError(t, <-done)
	a := loadExecution(t, ctx, observer, store, req.CommandID)
	require.Equal(t, repo.FinancialCommandSucceeded, a.Status)
	require.JSONEq(t, `{"id":"3380f1e4-ed8c-5a43-b897-64f33c7f9dd2"}`, string(a.Result))
}

func TestFinancialCommandExecutionConflictedPrerequisitePostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	id := uuid.New()
	intent := map[string]string{"request_id": uuid.NewString()}
	ensureExecution(t, ctx, pool, store, id, "point_settlement.activate_new_position", intent, now)
	worker := claimExecution(t, ctx, pool, store, id, now, time.Second)
	require.NoError(t, observeExecution(ctx, pool, store, id, worker, json.RawMessage(`{"version":2}`), nil, now))
	err := observeExecution(ctx, observer, store, id, worker, json.RawMessage(`{"version":3}`), nil, now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	dependent := commandreceipt.ExecutionRequest{
		CommandID: uuid.New(), Operation: "point_settlement.request", Intent: intent,
		Clock: adapterclock.NewFixed(now, time.UTC), Policy: commandreceipt.NeverReplayAmbiguous,
		Prerequisites: []commandreceipt.ExecutionPrerequisite{{CommandID: id, Operation: "point_settlement.activate_new_position", Validate: func(repo.FinancialCommandExecution) error { return nil }}},
	}
	_, err = commandreceipt.RunExclusive(ctx, pool, store, dependent, func(context.Context) (map[string]string, error) {
		t.Error("dependent financial command must not dispatch")
		return nil, nil
	})
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := store.Lock(ctx, tx, dependent.CommandID)
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}
