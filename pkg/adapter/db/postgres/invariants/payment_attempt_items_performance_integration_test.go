//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Measure the actual repository entry point, including all row-level financial
// guards. Seed distinct accrued charges before tracing; they are not created
// by the payment. A snapshot must have one principal row and every charge.
func TestPaymentAttemptItemInsertStatementGrowth(t *testing.T) {
	for _, n := range []int{1, 10, 50, 99, 100} {
		t.Run(fmt.Sprintf("items-%d", n), func(t *testing.T) {
			f, items, amount, now := seedAttemptItemSnapshot(t, n)
			trace := &collectionPerfTrace{}
			cfg := f.pool.Config()
			cfg.ConnConfig.Tracer = trace
			pool, err := postgres.NewPool(f.ctx, cfg)
			require.NoError(t, err)
			defer pool.Close()

			trace.take()
			started := time.Now()
			attempt, err := persistAttemptItemSnapshot(f, pool, uuid.NewString(), items, amount, now, nil)
			elapsed := time.Since(started)
			queries := trace.take()
			require.NoError(t, err)

			var inserts, txStatements, domainSQL int
			for _, statement := range queries {
				sql := strings.ToUpper(strings.TrimSpace(statement.SQL))
				switch {
				case sql == "BEGIN" || sql == "COMMIT" || sql == "ROLLBACK":
					txStatements++
				default:
					domainSQL++
				}
				if strings.HasPrefix(sql, "INSERT INTO PAYMENT_ATTEMPT_ITEMS") {
					inserts++
				}
			}
			t.Logf("PAYMENT_ATTEMPT_ITEM_PERF items=%d domain_sql=%d insert_sql=%d transaction_statements=%d elapsed=%s", n, domainSQL, inserts, txStatements, elapsed)
			require.Len(t, attempt.Items, n)
			require.Equal(t, amount, attempt.AmountMinor)
			actualAmount, ok := model.PayableAmountFromItems(attempt.Items)
			require.True(t, ok)
			require.Equal(t, amount, actualAmount)

			// Order of persisted items follows the established repository ordering,
			// not the caller's order. Compare the exact distinct source facts.
			bySource := make(map[uuid.UUID]model.PaymentAttemptItem, n)
			for _, row := range attempt.Items {
				require.NotContains(t, bySource, row.SourceID)
				require.Equal(t, attempt.ID, row.PaymentAttemptID)
				bySource[row.SourceID] = row
			}
			for _, want := range items {
				got := bySource[want.SourceID]
				require.Equal(t, want.ItemType, got.ItemType)
				require.Equal(t, want.AmountMinor, got.AmountMinor)
				require.Equal(t, want.Effect, got.Effect)
			}

			var persisted int
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM payment_attempt_items WHERE payment_attempt_id=$1", attempt.ID).Scan(&persisted))
			require.Equal(t, n, persisted)
			require.Equal(t, 1, inserts, "all snapshot rows should use one set-based SQL INSERT")
			require.Equal(t, 3, domainSQL, "parent insert, item insert, snapshot read")
			require.Equal(t, 2, txStatements, "one begin and one commit")
		})
	}
}

// Both immediate and deferred guards must reject the entire attempt, leaving
// no child, parent, changed charge, or consumed idempotency key.
func TestPaymentAttemptItemBulkInsertAtomicity(t *testing.T) {
	for _, name := range []string{"duplicate", "missing", "overflow", "wrong_amount"} {
		t.Run(name, func(t *testing.T) {
			f, valid, amount, now := seedAttemptItemSnapshot(t, 10)
			invalid := append([]model.PaymentAttemptItem(nil), valid...)
			switch name {
			case "duplicate":
				invalid = append(invalid, invalid[len(invalid)-1])

			case "missing":
				invalid = invalid[:len(invalid)-1]

			case "overflow":
				invalid[len(invalid)-1].AmountMinor = uint64(math.MaxInt64) + 1

			case "wrong_amount":
				invalid[len(invalid)-1].AmountMinor++
			}

			key := uuid.NewString()
			_, err := persistAttemptItemSnapshot(f, f.pool, key, invalid, amount, now, nil)
			require.Error(t, err)
			var parents, children, applied int
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM payment_attempts WHERE installment_id=$1", f.installment).Scan(&parents))
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM payment_attempt_items").Scan(&children))
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_status='applied'", f.installment).Scan(&applied))
			require.Zero(t, parents)
			require.Zero(t, children)
			require.Equal(t, len(valid)-1, applied)

			retried, err := persistAttemptItemSnapshot(f, f.pool, key, valid, amount, now, nil)
			require.NoError(t, err)
			require.Len(t, retried.Items, len(valid))
		})
	}
}

// EXPLAIN executes the exact SQL captured from the real adapter, not a copied
// approximation. The first execution and the measured plan are both rolled
// back. The normal test above separately proves deferred checks at commit.
func TestPaymentAttemptItemBulkInsertExplain(t *testing.T) {
	f, items, amount, now := seedAttemptItemSnapshot(t, 100)
	trace := &collectionPerfTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()

	rollback := errors.New("rollback-only plan measurement")
	trace.take()
	key := uuid.NewString()
	_, err = persistAttemptItemSnapshot(f, pool, key, items, amount, now, rollback)
	require.ErrorIs(t, err, rollback)
	var statement string
	var args []any
	for _, query := range trace.take() {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query.SQL)), "INSERT INTO PAYMENT_ATTEMPT_ITEMS") {
			require.Empty(t, statement)
			statement, args = query.SQL, query.Args
		}
	}

	require.NotEmpty(t, statement)
	require.Len(t, args, 6)
	err = pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptQ := paymentattemptrp.New().Tx(tx)
			parent, err := attemptQ.Create(
				ctx,
				model.ContractID(f.contract),
				model.InstallmentID(f.installment),
				amount,
				model.IRRCurrency,
				model.CreatedPaymentAttemptState,
				model.GatewayPaymentChannel,
				key,
				"sha256:"+strings.Repeat("a", 64),
				now,
				now,
			)
			if err != nil {
				return err
			}

			args[0] = parent.ID
			rows, err := tx.(*postgres.Tx).Tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "+statement, args...)
			if err != nil {
				return err
			}

			defer rows.Close()
			var plan []string
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					return err
				}

				plan = append(plan, line)
			}

			if err := rows.Err(); err != nil {
				return err
			}

			t.Logf("PAYMENT_ATTEMPT_ITEM_EXPLAIN\n%s", strings.Join(plan, "\n"))
			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)

	var parents int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM payment_attempts WHERE installment_id=$1", f.installment).Scan(&parents))
	require.Zero(t, parents)
}

func persistAttemptItemSnapshot(
	f *fixture,
	pool *postgres.Pool,
	key string,
	items []model.PaymentAttemptItem,
	amount uint64,
	now time.Time,
	afterCreate error,
) (model.PaymentAttempt, error) {
	var attempt model.PaymentAttempt
	err := pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptQ := paymentattemptrp.New().Tx(tx)
			var createErr error
			attempt, createErr = attemptQ.CreateWithItems(
				ctx,
				model.ContractID(f.contract),
				model.InstallmentID(f.installment),
				amount,
				model.IRRCurrency,
				model.CreatedPaymentAttemptState,
				model.GatewayPaymentChannel,
				key,
				"sha256:"+strings.Repeat("a", 64),
				items,
				now,
				now,
			)
			if createErr != nil {
				return createErr
			}

			return afterCreate
		})
	})
	return attempt, err
}

func seedAttemptItemSnapshot(t *testing.T, n int) (*fixture, []model.PaymentAttemptItem, uint64, time.Time) {
	t.Helper()
	f := newFixture(t, true)
	now := time.Now().UTC().Truncate(time.Microsecond)
	due := now.Truncate(24*time.Hour).AddDate(0, 0, -n-4)
	f.exec(t, `
UPDATE installments
SET due_at = $2, status = 'due'
WHERE id = $1
`, f.installment, due)
	f.exec(t, `
INSERT INTO installment_charges (
    installment_id,
    charge_type,
    charge_status,
    amount_minor,
    currency,
    payer_type,
    recipient_type,
    policy_id,
    policy_version,
    assessed_at,
    due_at
)
SELECT
    $1,
    'late_fee',
    'applied',
    1,
    'IRR',
    'customer',
    'platform',
    'collections_default',
    'v3',
    $2::timestamptz + make_interval(days => item + 2),
    $2::timestamptz + make_interval(days => item + 2)
FROM generate_series(1, $3::integer) AS item
`, f.installment, due, n-1)

	var installment model.Installment
	var charges []model.InstallmentCharge
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := installmentrp.New().Conn(conn)
		chargeQ := installmentchargerp.New().Conn(conn)
		var err error
		installment, err = installmentQ.GetByID(ctx, model.InstallmentID(f.installment))
		if err != nil {
			return err
		}

		charges, err = chargeQ.ListByInstallmentIDs(ctx, []model.InstallmentID{installment.ID})
		return err
	}))
	items, err := model.BuildPaymentAttemptItems(installment, charges)
	require.NoError(t, err)
	require.Len(t, items, n)
	amount, ok := model.PayableAmountFromItems(items)
	require.True(t, ok)
	return f, items, amount, now
}
