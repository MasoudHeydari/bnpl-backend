//go:build development && integration

package invariants

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

func TestCollectionReconciliationQueueProgress(t *testing.T) {
	for _, limit := range []int{1, 2, 100} {
		t.Run(fmt.Sprintf("batch-%d", limit), func(t *testing.T) {
			seed := seedMonthlyCollectionFixtures(t, 3)
			f, clk := seed.f, seed.clk
			ctx := f.ctx
			batches, ids := repaymentbatchrp.New(), uuidgen.New()
			client := &lostCollectionCommand{Client: seed.fc}
			applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
			require.NoError(t, err)
			uc, err := repaymentbatchuc.New(f.pool, batches, client, financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
			require.NoError(t, err)
			resolver := repaymentbatchuc.NewPrincipalFinancialInstructionsResolver()
			uc.WithFinancialInstructionsResolver(resolver)
			now := clk.Now()
			// Healthy durable claims and actual FC Create operations with lost ACK.
			// Use legitimate distinct obligations so no active claim overlaps.
			healthy := make([]uuid.UUID, 0, 3)
			for _, installment := range seed.selected {
				client.loseCreate = true
				row, err := uc.CreateForCustomer(ctx, model.ExternalSubjectID(seed.subject), []model.InstallmentID{installment}, uuid.NewString(), "sep", fixtureCollectionURLs())
				require.NoError(t, err)
				require.Nil(t, row.FinancialCollectionPaymentID)
				healthy = append(healthy, row.ID)
			}
			// Corrupted persisted snapshot is a deliberately invalid old fixture,
			// not an alteration of the financial path under test. DB schema admits
			// JSON objects; Reconcile must isolate the invalid plan before RPC.
			poison := []uuid.UUID{uuid.New(), uuid.New()}
			for i, id := range poison {
				f.exec(t, `INSERT INTO repayment_batches(id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,next_reconciliation_at,created_at,updated_at,create_request,create_fingerprint) VALUES ($1,$2,$3,$4,'{}','IRR',100,'created',$5,$5,$5,'{}','sha256:'||repeat('a',64))`, id, f.customer, seed.externalCustomer, uuid.NewString(), now.Add(time.Duration(i-10)*time.Minute))
			}
			clk.Time = now.Add(time.Minute)
			failurePasses := 0
			for range 8 {
				if err := uc.ReconcileDue(ctx, limit); err != nil {
					require.True(t, cerr.IsCode(err, cerr.CodeConflict), "expect only corrupt snapshot failures: %v", err)
					failurePasses++
				}
			}
			expectedFailurePasses := 1
			if limit == 1 {
				expectedFailurePasses = 2
			}
			require.Equal(t, expectedFailurePasses, failurePasses)
			var bound int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batches WHERE id=ANY($1) AND financial_collection_payment_id IS NOT NULL AND status='requires_action'`, healthy).Scan(&bound))
			assert.Equal(t, 3, bound, "healthy rows must progress despite oldest poison rows")
			var active int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=ANY($1) AND released_at IS NULL`, healthy).Scan(&active))
			require.Equal(t, 3, active)
			var stillDue int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batches WHERE id=ANY($1) AND next_reconciliation_at <= $2`, poison, clk.Now()).Scan(&stillDue))
			assert.Zero(t, stillDue, "poison retry must not remain continuously due")
			for _, id := range poison {
				var due time.Time
				var generation int64
				var reason string
				require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT next_reconciliation_at,reconciliation_generation,reconciliation_retry_reason
FROM repayment_batches WHERE id=$1`, id).Scan(&due, &generation, &reason))
				require.EqualValues(t, 1, generation)
				require.Equal(t, "integrity_conflict", reason)
				require.True(t, due.Equal(clk.Now().Add(5*time.Minute)))
			}
			require.EqualValues(t, 3, client.createCalls.Load(), "bound healthy collections must recover by lookup, not new Create")
		})
	}
}

// Independent connections hold the first claim open at the DB boundary. The
// second claim must skip the locked row, not block or claim the same work.
func TestCollectionReconciliationClaimFencing(t *testing.T) {
	seed := seedMonthlyCollectionFixtures(t, 1)
	f, now := seed.f, seed.clk.Now()
	ctx := f.ctx
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	for i, id := range ids {
		f.exec(t, `INSERT INTO repayment_batches(id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,next_reconciliation_at,created_at,updated_at,create_request,create_fingerprint) VALUES ($1,$2,$3,$4,'{}','IRR',100,'created',$5,$5,$5,'{}','sha256:'||repeat('a',64))`, id, f.customer, seed.externalCustomer, uuid.NewString(), now.Add(time.Duration(i-10)*time.Minute))
	}
	batchRepo := repaymentbatchrp.New()
	firstClaim, release, firstDone := make(chan repo.CollectionReconciliationClaim, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		firstDone <- f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := batchRepo.Tx(tx)
				rows, err := q.ClaimReconciliationDue(ctx, now, now.Add(2*time.Minute), 1)
				if err != nil {
					return err
				}
				if len(rows) != 1 {
					return fmt.Errorf("first claim count %d", len(rows))
				}
				firstClaim <- rows[0]
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		})
	}()
	var first repo.CollectionReconciliationClaim
	select {
	case first = <-firstClaim:
	case err := <-firstDone:
		t.Fatalf("first claim did not reach barrier: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var second []repo.CollectionReconciliationClaim
	err := f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := batchRepo.Tx(tx)
			var err error
			second, err = q.ClaimReconciliationDue(ctx, now, now.Add(2*time.Minute), 1)
			return err
		})
	})
	close(release)
	require.NoError(t, <-firstDone)
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Equal(t, ids[0], first.BatchID)
	require.Equal(t, ids[1], second[0].BatchID)
	// Simulate process crash and lease expiry; no wall-clock sleep.
	later := now.Add(3 * time.Minute)
	var recovered []repo.CollectionReconciliationClaim
	require.NoError(t, f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := batchRepo.Tx(tx)
			var err error
			recovered, err = q.ClaimReconciliationDue(ctx, later, later.Add(2*time.Minute), 2)
			return err
		})
	}))
	require.Len(t, recovered, 2)
	for _, claim := range recovered {
		require.EqualValues(t, 2, claim.Generation)
	}
	// The original worker cannot overwrite a newer reservation.
	require.NoError(t, f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := batchRepo.Tx(tx)
			applied, err := q.ScheduleReconciliationClaim(ctx, first, later.Add(time.Hour), "stale_worker")
			require.False(t, applied, "the exact stale reservation was superseded")
			return err
		})
	}))
	var actual time.Time
	var generation int64
	var reason *string
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT next_reconciliation_at,reconciliation_generation,reconciliation_retry_reason FROM repayment_batches WHERE id=$1`, first.BatchID).Scan(&actual, &generation, &reason))
	require.True(t, actual.Equal(later.Add(2*time.Minute)))
	require.EqualValues(t, 2, generation)
	require.Nil(t, reason)

	// An exact completion can legitimately schedule its retry at the same
	// instant as the claimed lease deadline. It still must not apply twice.
	var fresh repo.CollectionReconciliationClaim
	for _, candidate := range recovered {
		if candidate.BatchID == first.BatchID {
			fresh = candidate
		}
	}
	require.Equal(t, first.BatchID, fresh.BatchID)
	require.Zero(t, fresh.ConsecutiveFailures)
	require.NoError(t, f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := batchRepo.Tx(tx)
			applied, err := q.ScheduleReconciliationClaim(ctx, fresh, fresh.ClaimUntil, "reconciliation_failed")
			require.True(t, applied)
			return err
		})
	}))
	require.NoError(t, f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := batchRepo.Tx(tx)
			applied, err := q.ScheduleReconciliationClaim(ctx, fresh, fresh.ClaimUntil.Add(time.Hour), "duplicate")
			require.False(t, applied)
			return err
		})
	}))
	var failures int64
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT next_reconciliation_at,reconciliation_generation,reconciliation_retry_reason,reconciliation_consecutive_failures
FROM repayment_batches WHERE id=$1`, fresh.BatchID).Scan(&actual, &generation, &reason, &failures))
	require.True(t, actual.Equal(fresh.ClaimUntil))
	require.Equal(t, fresh.Generation, generation)
	require.EqualValues(t, 1, failures)
	require.NotNil(t, reason)
	require.Equal(t, "reconciliation_failed", *reason)
}
