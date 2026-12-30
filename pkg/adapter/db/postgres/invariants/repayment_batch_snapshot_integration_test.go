//go:build development && integration

package invariants

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestRepaymentBatchAcceptedSnapshotIdentity(t *testing.T) {
	f := newFixture(t, true)
	batchID := uuid.New()
	financialID := uuid.NewString()
	f.exec(t, `INSERT INTO repayment_batches (
		id, customer_id, external_customer_id, idempotency_key, snapshot, currency, total_amount_minor, status, created_at, updated_at
	) SELECT $1, id, external_customer_id, 'immutable-snapshot-test', '{}'::jsonb, 'IRR', 100, 'created', now(), now()
	FROM customer_profiles WHERE id=$2`, batchID, f.customer)

	batches := repaymentbatchrp.New()
	now := time.Now().UTC()
	advance := func(version, revision int64, id *string, status model.RepaymentBatchStatus) (repo.RepaymentBatchRow, error) {
		var row repo.RepaymentBatchRow
		err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				batchesQ := batches.Tx(tx)
				var err error
				row, err = batchesQ.Advance(
					ctx,
					batchID,
					version,
					status,
					id,
					revision,
					nil,
					nil,
					now,
					false,
				)
				return err
			})
		})
		return row, err
	}

	now = now.Truncate(time.Microsecond)
	var bound repo.RepaymentBatchRow
	err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			bound, err = batches.Tx(tx).BindAcceptance(ctx, batchID, 1, financialID, 1, strings.Repeat("a", 64), now, now.Add(10*time.Minute), now)
			return err
		})
	})
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("a", 64), *bound.SnapshotFingerprint)
	require.True(t, bound.SnapshotExpiresAt.Equal(now.Add(10*time.Minute)))
	prepared, err := advance(bound.Version, 1, &financialID, model.PreparedRepaymentBatchStatus)
	require.NoError(t, err)
	require.EqualValues(t, 1, prepared.SnapshotRevision)
	require.Equal(t, financialID, *prepared.FinancialCollectionPaymentID)

	_, err = advance(prepared.Version, 2, &financialID, model.ReconcilingRepaymentBatchStatus)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	otherID := uuid.NewString()
	_, err = advance(prepared.Version, 1, &otherID, model.ReconcilingRepaymentBatchStatus)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	// A lifecycle-only update must retain the exact accepted revision.
	next, err := advance(prepared.Version, 1, &financialID, model.ReconcilingRepaymentBatchStatus)
	require.NoError(t, err)
	require.EqualValues(t, 1, next.SnapshotRevision)
	require.EqualValues(t, prepared.Version+1, next.Version)
	_, err = advance(prepared.Version, 1, &financialID, model.PreparedRepaymentBatchStatus)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	for _, statement := range []string{
		"UPDATE repayment_batches SET snapshot_revision=2 WHERE id=$1",
		"UPDATE repayment_batches SET snapshot_fingerprint=repeat('b',64) WHERE id=$1",
		"UPDATE repayment_batches SET snapshot_accepted_at=snapshot_accepted_at+interval '1 second' WHERE id=$1",
		"UPDATE repayment_batches SET snapshot_expires_at=snapshot_expires_at+interval '1 second' WHERE id=$1",
		"UPDATE repayment_batches SET financial_collection_payment_id=NULL,snapshot_revision=0 WHERE id=$1",
		"UPDATE repayment_batches SET financial_collection_payment_id=gen_random_uuid()::text WHERE id=$1",
	} {
		_, err := f.pool.Pool.Exec(f.ctx, statement, batchID)
		assertViolation(t, err, "BN004")
	}

	f.exec(t, "UPDATE repayment_batches SET start_idempotency_key='first',start_fingerprint='original',start_request='{}'::jsonb WHERE id=$1", batchID)
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE repayment_batches SET start_idempotency_key='second' WHERE id=$1", batchID)
	assertViolation(t, err, "BN004")
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE repayment_batches SET start_fingerprint='changed' WHERE id=$1", batchID)
	assertViolation(t, err, "BN004")
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE repayment_batches SET start_request='{\"changed\":true}'::jsonb WHERE id=$1", batchID)
	assertViolation(t, err, "BN004")

	var storedRevision int64
	var storedFinancialID, storedStartKey, storedFingerprint string
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT snapshot_revision, financial_collection_payment_id, start_idempotency_key, start_fingerprint
FROM repayment_batches WHERE id=$1`, batchID).Scan(&storedRevision, &storedFinancialID, &storedStartKey, &storedFingerprint))
	require.EqualValues(t, 1, storedRevision)
	require.Equal(t, financialID, storedFinancialID)
	require.Equal(t, "first", storedStartKey)
	require.Equal(t, "original", storedFingerprint)

	terminal, err := advance(next.Version, 1, &financialID, model.FailedRepaymentBatchStatus)
	require.NoError(t, err)
	_, err = advance(terminal.Version, 1, &financialID, model.ReconcilingRepaymentBatchStatus)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "a terminal collection must not be reopened: %v", err)
}

func TestRepaymentBatchReleaseAndReceiptEvidence(t *testing.T) {
	f := newFixture(t, true)
	batches := repaymentbatchrp.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	createBound := func(key string) (uuid.UUID, repo.RepaymentBatchRow) {
		t.Helper()
		id := uuid.New()
		f.exec(t, `INSERT INTO repayment_batches (
			id, customer_id, external_customer_id, idempotency_key, snapshot, currency, total_amount_minor, status, created_at, updated_at
		) SELECT $1, id, external_customer_id, $2, '{}'::jsonb, 'IRR', 100, 'created', now(), now()
		FROM customer_profiles WHERE id=$3`, id, key, f.customer)
		var row repo.RepaymentBatchRow
		require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var err error
				row, err = batches.Tx(tx).BindAcceptance(ctx, id, 1, uuid.NewString(), 1, strings.Repeat("c", 64), now, now.Add(10*time.Minute), now)
				return err
			})
		}))
		return id, row
	}
	id, row := createBound("release")
	f.exec(t, "INSERT INTO repayment_batch_installment_claims(installment_id,batch_id,created_at) VALUES($1,$2,$3)", f.installment, id, now)
	release := func(financialID string, revision int64) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := batches.Tx(tx)
				if _, err := q.RecordRelease(ctx, id, row.Version, financialID, revision, now, now); err != nil {
					return err
				}
				return q.ReleaseClaims(ctx, id, now)
			})
		})
	}
	require.Error(t, release(uuid.NewString(), 1))
	require.Error(t, release(*row.FinancialCollectionPaymentID, 2))
	var claims int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", id).Scan(&claims))
	require.Equal(t, 1, claims)
	require.NoError(t, release(*row.FinancialCollectionPaymentID, 1))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", id).Scan(&claims))
	require.Zero(t, claims)
	_, err := f.pool.Pool.Exec(f.ctx, "UPDATE repayment_batches SET released_at=released_at+interval '1 second' WHERE id=$1", id)
	assertViolation(t, err, "BN004")

	id, row = createBound("settlement")
	receipt := uuid.NewString()
	evidence := repo.RepaymentBatchSettlementEvidence{ReceiptID: &receipt, Payload: []byte(`{"posted_allocations":[{"allocation_id":"original"}]}`)}
	persist := func(e repo.RepaymentBatchSettlementEvidence) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return batches.Tx(tx).RecordSettlement(ctx, uuid.New(), id, *row.FinancialCollectionPaymentID, 1,
					model.IRRCurrency, 100, now, now, e, []repo.RepaymentBatchSettlementAllocation{
						{ID: uuid.New(), InstallmentID: model.InstallmentID(f.installment), AmountMinor: 100, Currency: model.IRRCurrency, PostingReference: "original"},
					})
			})
		})
	}
	require.NoError(t, persist(evidence))
	require.NoError(t, persist(evidence))
	changed := evidence
	changed.Payload = []byte(`{"posted_allocations":[{"allocation_id":"different"}]}`)
	require.Error(t, persist(changed))
	var storedReceipt string
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT primary_receipt_id FROM repayment_batch_settlements WHERE batch_id=$1", id).Scan(&storedReceipt))
	require.Equal(t, receipt, storedReceipt)
}
