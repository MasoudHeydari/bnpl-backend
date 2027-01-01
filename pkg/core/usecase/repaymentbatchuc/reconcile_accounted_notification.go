package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CollectionAccountedNotification is a wake-up, not accounting authority. The
// event's journal locator is validated but is never substituted for an FC
// allocation posting reference or a local financial command identity.
type CollectionAccountedNotification struct {
	EventID          uuid.UUID      `json:"event_id"`
	SnapshotID       uuid.UUID      `json:"snapshot_id"`
	SnapshotRevision int64          `json:"snapshot_revision"`
	PaymentIntentID  uuid.UUID      `json:"payment_intent_id"`
	PaymentAttemptID uuid.UUID      `json:"payment_attempt_id"`
	JournalEntryID   uuid.UUID      `json:"journal_entry_id"`
	AmountMinor      uint64         `json:"amount_minor"`
	Currency         model.Currency `json:"currency"`
}

func (in CollectionAccountedNotification) Validate() error {
	const op = "repaymentbatchuc.CollectionAccountedNotification.Validate"
	if in.EventID == uuid.Nil || in.SnapshotID == uuid.Nil || in.SnapshotRevision < 1 ||
		in.PaymentIntentID == uuid.Nil || in.PaymentAttemptID == uuid.Nil || in.JournalEntryID == uuid.Nil || in.AmountMinor == 0 || !in.Currency.IsValid() {
		return cerr.InvalidArgument(fmt.Errorf("%s: invalid accounting notification", op))
	}

	return nil
}

// errCollectionNotificationMismatch is restricted to contradictory notification
// identity/economics, not database errors that happen to use InvalidArgument.
var errCollectionNotificationMismatch = errors.New("collection notification evidence mismatch")

// ReconcileAccountedNotification shares the authoritative snapshot observation
// and posted applier with polling. It never initiates Prepare, Start, Release,
// admission or replacement merely because a notification arrived.
func (uc *UseCase) ReconcileAccountedNotification(ctx context.Context, in CollectionAccountedNotification) error {
	return uc.reconcileAccountedNotification(ctx, in, nil)
}

func (uc *UseCase) reconcileAccountedNotification(
	ctx context.Context,
	in CollectionAccountedNotification,
	finalize collectionConflictFinalizer,
) error {
	const op = "repaymentbatchuc.UseCase.ReconcileAccountedNotification"
	if err := in.Validate(); err != nil {
		return err
	}

	// The FC event identifies the accepted collection snapshot, NOT the BNPL
	// root, payment intent, attempt, or mutable aggregate revision.
	result, err := uc.financial.GetByID(ctx, in.SnapshotID.String())
	if err != nil {
		return err
	}

	if result.SourceID == uuid.Nil || result.CollectionPaymentID != in.SnapshotID.String() || result.AcceptedSnapshot == nil {
		return fmt.Errorf("%s: FC returned incomplete or unrelated snapshot evidence", op)
	}

	if result.SnapshotRevision != in.SnapshotRevision || result.AcceptedSnapshot.AmountMinor != in.AmountMinor || result.AcceptedSnapshot.Currency != in.Currency {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w: notification differs from accepted snapshot", op, errCollectionNotificationMismatch))
	}

	row, err := uc.load(ctx, result.SourceID)
	if err != nil {
		// The local Prepare transaction normally precedes remote acceptance.
		// Do not acknowledge a missing local binding as a successful apply.
		return err
	}

	plan, err := planFromRow(row)
	if err != nil {
		return err
	}

	if row.TotalAmountMinor != in.AmountMinor || row.Currency != in.Currency {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w: notification differs from local immutable economics", op, errCollectionNotificationMismatch))
	}

	if !result.IsAuthoritativelySettled() && !result.HasReversalEvidence() {
		// A notification can race read visibility. Keep delivery retryable;
		// ordinary polling independently recovers this exact collection.
		return cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative accounting is not yet visible", op))
	}

	intent, attempt := result.PaymentIntentID, result.PaymentAttemptID
	if receipt := result.ReceiptFirstAccounting; receipt != nil {
		intent, attempt = receipt.AppliedPaymentIntentID, receipt.AppliedPaymentAttemptID
	}

	matchedAttempt := intent == in.PaymentIntentID.String() && attempt == in.PaymentAttemptID.String()
	if !matchedAttempt && !result.HasReversalEvidence() {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w: notification does not identify the authoritative applied attempt", op, errCollectionNotificationMismatch))
	}

	// The notification is only a wake-up. A reversal obtained by authoritative
	// Get is independent evidence, even when the notification is inconsistent.
	row, err = uc.observeStatusWithConflictFinalizer(ctx, row, result, finalize)
	if err != nil {
		return err
	}

	if !matchedAttempt {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w: notification does not identify the authoritative applied attempt", op, errCollectionNotificationMismatch))
	}

	if result.HasReversalEvidence() {
		return nil
	}

	return uc.reconcileAuthoritativePosting(ctx, row, plan, result)
}

// reconcileAuthoritativePosting is the single posting path shared by worker
// observations and validated notification wake-ups. The existing locked
// application verifies durable allocation identity and releases exposure once.
func (uc *UseCase) reconcileAuthoritativePosting(ctx context.Context, row repo.RepaymentBatchRow, plan collectionpayment.Plan, result extcollection.Result) error {
	const op = "repaymentbatchuc.UseCase.reconcileAuthoritativePosting"
	if !result.IsAuthoritativelySettled() {
		return cerr.Conflict(fmt.Errorf("%s: result does not contain authoritative posting", op))
	}

	if row.Status != model.PostedRepaymentBatchStatus {
		if err := extcollection.VerifyPostedAllocations(plan, result); err != nil {
			return fmt.Errorf("%s: %w: FC posting mismatch: %w", op, errReconciliationEvidenceConflict, err)
		}
	}

	return uc.applyPostedInTransaction(ctx, row, plan, result)
}
