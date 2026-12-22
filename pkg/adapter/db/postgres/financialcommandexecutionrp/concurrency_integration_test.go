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
		Now: time.Now().UTC(),
	}

	var sends atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
				if sends.Add(1) == 1 {
					close(started)
					<-release
				}

				return map[string]string{"id": "ent-1"}, nil
			})
		}(i)
	}

	<-started
	close(release)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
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
		Intent: map[string]string{"destination": "a"}, Policy: commandreceipt.ReplayExactIdempotent, Now: now,
	}, func(context.Context) (map[string]string, error) { return map[string]string{"id": "ent-1"}, nil })
	require.NoError(t, err)

	_, err = commandreceipt.RunExclusive(ctx, pool, store, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "b"}, Policy: commandreceipt.ReplayExactIdempotent, Now: now,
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
		Policy: commandreceipt.NeverReplayAmbiguous, Now: time.Now().UTC(), Lease: time.Second,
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
		Policy: commandreceipt.NeverReplayAmbiguous, Now: time.Now().UTC(),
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
		Policy: commandreceipt.NeverReplayAmbiguous, Now: time.Now().UTC(),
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
			Policy: commandreceipt.NeverReplayAmbiguous, Now: time.Now().UTC(),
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
		Policy: commandreceipt.NeverReplayAmbiguous, Now: time.Now().UTC(),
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

func (s failingUnresolvedStore) MarkUnresolved(context.Context, repo.Tx, uuid.UUID, time.Time) error {
	return cerr.InternalError(fmt.Errorf("forced unresolved persistence failure"))
}
