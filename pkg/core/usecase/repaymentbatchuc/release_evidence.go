package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// collectionReleaseEvidence retains the immutable FC retirement reason and
// technical history. No provider link is persisted or synthesized.
type collectionReleaseEvidence struct {
	Reason            string    `json:"reason"`
	PaymentIntentID   string    `json:"payment_intent_id"`
	PaymentAttemptID  string    `json:"payment_attempt_id"`
	PaymentSessionID  string    `json:"payment_session_id"`
	ReleasedAt        time.Time `json:"released_at"`
	AggregateRevision int64     `json:"aggregate_revision"`
}

// recordReleasedInTx persists the authoritative release receipt and releases
// exact local claims in one transaction under the batch lock.
func (uc *UseCase) recordReleasedInTx(ctx context.Context, q repo.RepaymentBatchTxQueryer, current repo.RepaymentBatchRow, result extcollection.Result) (repo.RepaymentBatchRow, error) {
	const op = "repaymentbatchuc.UseCase.recordReleasedInTx"
	if err := result.ValidateReleaseEvidence(); err != nil {
		return current, fmt.Errorf("%s: %w: %v", op, errReconciliationEvidenceConflict, err)
	}
	if err := validateCollectionSnapshotIdentity(current, result); err != nil {
		return current, err
	}
	if err := validateAggregateObservation(current, result); err != nil {
		return current, err
	}
	if current.PositiveEvidenceObserved || isCollectionReversalReview(current) || current.Status == model.PostedRepaymentBatchStatus || current.Status == model.AccountingPendingRepaymentBatchStatus ||
		current.SnapshotAcceptedAt == nil || result.ReservationReleasedAt.Before(*current.SnapshotAcceptedAt) {
		return current, cerr.Conflict(fmt.Errorf("%s: release conflicts with prior financial evidence", op))
	}
	receipt := collectionReleaseEvidence{Reason: result.ReasonCode, PaymentIntentID: result.PaymentIntentID, PaymentAttemptID: result.PaymentAttemptID, PaymentSessionID: result.PaymentSessionID, ReleasedAt: result.ReservationReleasedAt.UTC(), AggregateRevision: result.AggregateRevision}
	if current.Status == model.ReleasedRepaymentBatchStatus {
		var prior collectionReleaseEvidence
		if json.Unmarshal(current.ReleaseEvidence, &prior) != nil || current.ReleasedAt == nil {
			return current, cerr.Conflict(fmt.Errorf("%s: missing persisted release receipt", op))
		}
		receipt.AggregateRevision = prior.AggregateRevision
		if prior != receipt || !current.ReleasedAt.Equal(receipt.ReleasedAt.Truncate(time.Microsecond)) {
			return current, cerr.Conflict(fmt.Errorf("%s: release receipt changed", op))
		}
		if result.AggregateRevision > current.LastAggregateRevision {
			return q.ObserveAggregate(ctx, current.ID, current.Version, result.AggregateRevision, false, uc.now())
		}
		return current, nil
	}
	evidence, err := json.Marshal(receipt)
	if err != nil {
		return current, err
	}
	stored, err := q.RecordRelease(ctx, current.ID, current.Version, result.CollectionPaymentID, result.SnapshotRevision, result.AggregateRevision, evidence, receipt.ReleasedAt.Truncate(time.Microsecond), uc.now())
	if err != nil {
		return current, err
	}
	if err := q.ReleaseClaims(ctx, current.ID, uc.now()); err != nil {
		return current, err
	}
	return stored, nil
}
