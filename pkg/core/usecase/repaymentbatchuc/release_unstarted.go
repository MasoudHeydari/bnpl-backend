package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func collectionNeverBound(result extcollection.Result) bool {
	return !result.HasReversalEvidence() && result.ProviderOutcome == extcollection.ProviderNotStarted &&
		result.PostingOutcome == extcollection.NotPosted &&
		result.PaymentIntentID == "" && result.PaymentAttemptID == "" && result.PaymentSessionID == "" && result.PaymentLink == "" &&
		result.ReceiptFirstAccounting == nil && result.SepRetryLineage == nil &&
		result.ProviderPaidAt == nil && result.PostedAt == nil && len(result.PostedAllocations) == 0
}

func (uc *UseCase) releaseUnstarted(ctx context.Context, row repo.RepaymentBatchRow, result extcollection.Result, claim *repo.CollectionReconciliationClaim) (extcollection.Result, error) {
	const op = "repaymentbatchuc.UseCase.releaseUnstarted"

	if isCollectionReversalReview(row) || !collectionNeverBound(result) {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("%s: collection already bound to provider or accounting", op))
	}
	input := extcollection.ReleaseInput{CollectionPaymentID: result.CollectionPaymentID, SnapshotRevision: result.SnapshotRevision}
	receipt, err := uc.financial.ReleaseUnstarted(ctx, input)
	if err != nil {
		return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliationFailure(
			ctx,
			row,
			row.FinancialCollectionPaymentID,
			row.SnapshotRevision,
			nil,
			claim,
		))
	}
	if err := receipt.Validate(input); err != nil {
		return extcollection.Result{}, fmt.Errorf("%s: %w: %w", op, errReconciliationEvidenceConflict, err)
	}
	result.Status = extcollection.Released
	result.ReservationReleasedAt = &receipt.ReleasedAt
	return result, uc.recordReleased(ctx, row, result)
}

func (uc *UseCase) recordReleased(ctx context.Context, row repo.RepaymentBatchRow, result extcollection.Result) error {
	const op = "repaymentbatchuc.UseCase.recordReleased"

	if result.Status != extcollection.Released || !collectionNeverBound(result) ||
		result.ReservationReleasedAt == nil || result.ReservationReleasedAt.IsZero() ||
		row.SnapshotAcceptedAt == nil || result.ReservationReleasedAt.Before(*row.SnapshotAcceptedAt) {
		return fmt.Errorf("%s: %w: FC collection release evidence is incomplete or inconsistent", op, errReconciliationEvidenceConflict)
	}
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.LockByID(ctx, row.ID)
			if err != nil {
				return err
			}
			if err := validateCollectionSnapshotIdentity(current, result); err != nil {
				return err
			}
			if err := validateAggregateObservation(current, result); err != nil {
				return err
			}
			if isCollectionReversalReview(current) {
				return cerr.Conflict(fmt.Errorf("%s: collection is awaiting reversal review", op))
			}

			if current.Status == model.ReleasedRepaymentBatchStatus {
				if current.ReleasedAt == nil || !current.ReleasedAt.Equal(result.ReservationReleasedAt.Truncate(time.Microsecond)) {
					return cerr.Conflict(fmt.Errorf("collection release receipt changed"))
				}
				return nil
			}
			if _, err := q.RecordRelease(ctx, current.ID, current.Version, result.CollectionPaymentID,
				result.SnapshotRevision, result.ReservationReleasedAt.UTC().Truncate(time.Microsecond), uc.now()); err != nil {
				return err
			}
			return q.ReleaseClaims(ctx, current.ID, uc.now())
		})
	})
}
