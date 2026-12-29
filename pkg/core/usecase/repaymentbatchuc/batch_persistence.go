package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// validateCollectionSnapshotIdentity runs before a status observation is exposed
// to the customer or applied economically. Only the first FC acceptance can
// bind a new collection identity; later aggregate revisions do not replace it.
func validateCollectionSnapshotIdentity(row repo.RepaymentBatchRow, result extcollection.Result) error {
	const op = "repaymentbatchuc.validateCollectionSnapshotIdentity"

	if result.SourceID != row.ID || result.CollectionPaymentID == "" || result.SnapshotRevision < 1 {
		return fmt.Errorf("%s: missing or mismatched collection source", op)
	}

	if row.FinancialCollectionPaymentID != nil &&
		(*row.FinancialCollectionPaymentID != result.CollectionPaymentID || row.SnapshotRevision != result.SnapshotRevision) {
		return fmt.Errorf("%s: accepted collection snapshot identity changed", op)
	}

	return nil
}

func planFromRow(row repo.RepaymentBatchRow) (collectionpayment.Plan, error) {
	var plan collectionpayment.Plan
	if err := json.Unmarshal(row.Snapshot, &plan); err != nil {
		return collectionpayment.Plan{}, fmt.Errorf("repayment batch snapshot decode: %w", err)
	}

	if err := plan.Validate(); err != nil {
		return collectionpayment.Plan{}, err
	}

	if plan.ID != row.ID || plan.CustomerID != row.CustomerID ||
		plan.ExternalCustomerID != row.ExternalCustomerID ||
		plan.Currency != row.Currency || plan.TotalMinor != row.TotalAmountMinor {
		return collectionpayment.Plan{}, fmt.Errorf("repayment batch snapshot identity mismatch")
	}
	return plan, nil
}

func (uc *UseCase) load(ctx context.Context, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	var row repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		batchesQ := uc.batches.Conn(conn)
		var loadErr error
		row, loadErr = batchesQ.GetByID(ctx, id)
		return loadErr
	})
	return row, err
}

func (uc *UseCase) persistTransition(ctx context.Context, row repo.RepaymentBatchRow, next model.RepaymentBatchStatus,
	financialID *string, revision int64, poll *time.Time, reason *string) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			_, err := batchesQ.Advance(ctx, row.ID, row.Version, next,
				financialID, revision, poll, reason, uc.now())
			return err
		})
	})
}

func (uc *UseCase) scheduleReconciliation(ctx context.Context, row repo.RepaymentBatchRow,
	financialID *string, revision int64, reason *string) {
	poll := uc.now().Add(defaultReconciliationInterval)
	// Best effort on error paths. Persisted STARTING or CREATED still permits
	// operator recovery; successful remote effects must never be assumed failed.
	_ = uc.persistTransition(ctx, row, model.ReconcilingRepaymentBatchStatus,
		financialID, revision, &poll, reason)
}
