//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// TestCollectionReconciliationQueueExplain measures actual SQL plans in a
// disposable schema. Rows are synthetic scheduling data, not financial facts.
// Claim UPDATEs are rolled back so all workloads see the same distribution.
func TestCollectionReconciliationQueueExplain(t *testing.T) {
	seed := seedMonthlyCollectionFixtures(t, 1)
	f, now := seed.f, seed.clk.Now()
	ctx := f.ctx
	// Due, future due, terminal, manual review, live reservation, expired
	// reservation, retry backoff; financial effects are never triggered here.
	f.exec(t, `INSERT INTO repayment_batches(id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,next_reconciliation_at,reconciliation_generation,created_at,updated_at,create_request,create_fingerprint)
SELECT gen_random_uuid(),$1,$2,'bench-'||i,'{}','IRR',100,
CASE i%7 WHEN 2 THEN 'failed' WHEN 3 THEN 'manual_review' WHEN 6 THEN 'reconciling' ELSE 'created' END,
CASE i%7 WHEN 0 THEN $3::timestamptz-interval '5 minutes' WHEN 5 THEN $3::timestamptz-interval '2 minutes'
WHEN 2 THEN NULL WHEN 3 THEN NULL ELSE $3::timestamptz+interval '5 minutes' END,
CASE WHEN i%7 IN (4,5,6) THEN 1 ELSE 0 END,$3,$3,'{}','sha256:'||repeat('a',64)
FROM generate_series(1,100000) i`, f.customer, seed.externalCustomer, now)
	// Confirm the actual production index is the measured candidate before
	// comparing against the previous index in this disposable schema.
	var definition string
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname=current_schema() AND indexname='idx_repayment_batches_reconcile_due'`).Scan(&definition))
	require.Contains(t, definition, "(next_reconciliation_at, id)")
	f.exec(t, `DROP INDEX idx_repayment_batches_reconcile_due`)
	f.exec(t, `CREATE INDEX idx_repayment_batches_reconcile_due ON repayment_batches (next_reconciliation_at,created_at) WHERE status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending')`)
	f.exec(t, `ANALYZE repayment_batches`)
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batches`).Scan(&count))
	require.Equal(t, 100000, count)
	trace := &collectionPerfTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	rollback := errors.New("benchmark rollback")
	batches := repaymentbatchrp.New()
	// Observe production query rather than hand-copy the new claim SQL.
	claim := func() {
		err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := batches.Tx(tx)
				rows, err := q.ClaimReconciliationDue(ctx, now, now.Add(2*time.Minute), 100)
				if err != nil {
					return err
				}
				require.Len(t, rows, 100)
				return rollback
			})
		})
		require.ErrorIs(t, err, rollback)
	}
	trace.take()
	claim()
	var sql string
	var args []any
	for _, q := range trace.take() {
		if len(q.SQL) > 18 && q.SQL[:18] == "WITH candidates AS" {
			sql, args = q.SQL, q.Args
		}
	}
	require.NotEmpty(t, sql)
	// Prior SELECT is captured from the exact baseline query, before the
	// scheduler used a reservation. It did no write or locking.
	const baseline = `SELECT id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,financial_collection_payment_id,snapshot_revision,last_aggregate_revision,next_reconciliation_at,last_reason_code,version,created_at,updated_at,create_fingerprint,create_request,snapshot_fingerprint,snapshot_accepted_at,snapshot_expires_at,released_at FROM repayment_batches WHERE next_reconciliation_at <= $1 AND status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending') ORDER BY next_reconciliation_at,id LIMIT $2`
	explain := func(label, query string, bindings ...any) {
		tx, err := f.pool.Pool.Begin(ctx)
		require.NoError(t, err)
		defer tx.Rollback(ctx)
		var json []byte
		require.NoError(t, tx.QueryRow(ctx, `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) `+query, bindings...).Scan(&json))
		t.Logf("RECONCILIATION_EXPLAIN rows=%d %s %s", count, label, string(json))
	}
	explain("baseline_select", baseline, now, 100)
	explain("claim_existing_index", sql, args...)
	// Evaluate candidate in isolation before deciding if the source schema
	// merits an index change; no working database or test-only runtime path.
	f.exec(t, `DROP INDEX idx_repayment_batches_reconcile_due`)
	f.exec(t, `CREATE INDEX candidate_repayment_due_id ON repayment_batches (next_reconciliation_at,id) WHERE status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending')`)
	f.exec(t, `ANALYZE repayment_batches`)
	explain("claim_candidate_index", sql, args...)
}
