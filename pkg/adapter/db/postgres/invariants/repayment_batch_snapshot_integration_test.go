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
				row, err = batchesQ.Advance(ctx, batchID, version, status, id, revision, nil, nil, now)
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
}
