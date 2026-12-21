//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"encoding/json"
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
