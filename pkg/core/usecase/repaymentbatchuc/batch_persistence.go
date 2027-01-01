package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// errReconciliationEvidenceConflict identifies deterministic evidence errors
// without conflating them with a failed local database transaction.
var errReconciliationEvidenceConflict = errors.New("collection reconciliation evidence conflict")

// validateCollectionSnapshotIdentity runs before a status observation is exposed
// to the customer or applied economically. Only the first FC acceptance can
// bind a new collection identity; later aggregate revisions do not replace it.
func validateCollectionSnapshotIdentity(row repo.RepaymentBatchRow, result extcollection.Result) error {
	const op = "repaymentbatchuc.validateCollectionSnapshotIdentity"

	if result.SourceID != row.ID || result.CollectionPaymentID == "" || result.SnapshotRevision < 1 {
		return fmt.Errorf("%s: %w: missing or mismatched collection source", op, errReconciliationEvidenceConflict)
	}

	if row.FinancialCollectionPaymentID != nil &&
		(*row.FinancialCollectionPaymentID != result.CollectionPaymentID || row.SnapshotRevision != result.SnapshotRevision) {
		return fmt.Errorf("%s: %w: accepted collection snapshot identity changed", op, errReconciliationEvidenceConflict)
	}

	return nil
}

// validateAndBindSnapshot accepts only FC evidence that matches the locally
// frozen economic plan. The lifecycle revision cannot change this acceptance.
func (uc *UseCase) validateAndBindSnapshot(ctx context.Context, row repo.RepaymentBatchRow, result extcollection.Result) (repo.RepaymentBatchRow, error) {
	const op = "repaymentbatchuc.UseCase.validateAndBindSnapshot"

	if err := validateCollectionSnapshotIdentity(row, result); err != nil {
		return row, err
	}
	plan, err := planFromRow(row)
	if err != nil {
		return row, err
	}
	fingerprint, err := uc.financial.ExpectedSnapshotFingerprint(plan)
	if err != nil {
		return row, err
	}
	proof := result.AcceptedSnapshot
	if proof == nil || proof.Validate() != nil || proof.Fingerprint != fingerprint ||
		proof.AmountMinor != plan.TotalMinor || proof.Currency != plan.Currency {
		return row, fmt.Errorf("%s: %w: FC acceptance does not match immutable collection economics", op, errReconciliationEvidenceConflict)
	}

	// PostgreSQL timestamptz has microsecond precision. Normalize both
	// observations consistently before comparing persisted timestamps.
	acceptedAt := proof.AcceptedAt.UTC().Truncate(time.Microsecond)
	expiresAt := proof.ExpiresAt.UTC().Truncate(time.Microsecond)
	compare := func(current repo.RepaymentBatchRow) error {
		if err := validateCollectionSnapshotIdentity(current, result); err != nil {
			return err
		}
		if current.SnapshotFingerprint == nil || *current.SnapshotFingerprint != proof.Fingerprint ||
			current.SnapshotAcceptedAt == nil || !current.SnapshotAcceptedAt.Equal(acceptedAt) ||
			current.SnapshotExpiresAt == nil || !current.SnapshotExpiresAt.Equal(expiresAt) {
			return fmt.Errorf("%s: %w: FC accepted snapshot evidence changed", op, errReconciliationEvidenceConflict)
		}
		return nil
	}
	if row.FinancialCollectionPaymentID != nil {
		return row, compare(row)
	}
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.GetByID(ctx, row.ID)
			if err != nil {
				return err
			}
			if current.FinancialCollectionPaymentID != nil {
				row = current
				return compare(current)
			}
			row, err = q.BindAcceptance(ctx, current.ID, current.Version,
				result.CollectionPaymentID, result.SnapshotRevision, proof.Fingerprint, acceptedAt, expiresAt, uc.now())
			return err
		})
	})
	return row, err
}

func planFromRow(row repo.RepaymentBatchRow) (collectionpayment.Plan, error) {
	var plan collectionpayment.Plan
	if err := json.Unmarshal(row.Snapshot, &plan); err != nil {
		return collectionpayment.Plan{}, cerr.Conflict(fmt.Errorf("repaymentbatchuc.planFromRow: repayment batch snapshot decode: %w", err))
	}

	if err := plan.Validate(); err != nil {
		return collectionpayment.Plan{}, cerr.Conflict(err)
	}

	if plan.ID != row.ID || plan.CustomerID != row.CustomerID ||
		plan.ExternalCustomerID != row.ExternalCustomerID ||
		plan.Currency != row.Currency || plan.TotalMinor != row.TotalAmountMinor {
		return collectionpayment.Plan{}, cerr.Conflict(fmt.Errorf("repaymentbatchuc.planFromRow: repayment batch snapshot identity mismatch"))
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

func (uc *UseCase) persistReconciliationTransition(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	next model.RepaymentBatchStatus,
	financialID *string,
	revision int64,
	poll *time.Time,
	reason *string,
	claim *repo.CollectionReconciliationClaim,
	healthy bool,
) error {
	if claim != nil {
		if !claim.Matches(row) {
			return nil
		}

		if !healthy {
			// Persist orchestration metadata without consuming the worker's
			// scheduling reservation; ReconcileDue owns the failure deadline.
			poll = &claim.ClaimUntil
		}
	}

	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			_, err := batchesQ.Advance(
				ctx,
				row.ID,
				row.Version,
				next,
				financialID,
				revision,
				poll,
				reason,
				uc.now(),
				healthy,
			)
			if claim != nil && cerr.IsCode(err, cerr.CodeConflict) {
				current, lockErr := batchesQ.LockByID(ctx, row.ID)
				if lockErr != nil {
					return errors.Join(err, lockErr)
				}

				if !claim.Matches(current) || current.Status.IsTerminal() || current.Status == model.ManualReviewRepaymentBatchStatus {
					// A scheduling-only race or definitive success superseded
					// our mutable observation. No newer state may be erased.
					return nil
				}
			}

			return err
		})
	})
}

func (uc *UseCase) scheduleReconciliation(ctx context.Context, row repo.RepaymentBatchRow,
	financialID *string, revision int64, reason *string) error {
	return uc.scheduleReconciliationFailure(
		ctx,
		row,
		financialID,
		revision,
		reason,
		nil,
	)
}

func (uc *UseCase) scheduleReconciliationFailure(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	financialID *string,
	revision int64,
	reason *string,
	claim *repo.CollectionReconciliationClaim,
) error {
	poll := uc.now().Add(defaultReconciliationInterval)
	if reason == nil {
		reason = row.LastReasonCode
	}

	return uc.persistReconciliationTransition(
		ctx,
		row,
		model.ReconcilingRepaymentBatchStatus,
		financialID,
		revision,
		&poll,
		reason,
		claim,
		false,
	)
}

func (uc *UseCase) scheduleReconciliationObservation(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	reason *string,
	claim *repo.CollectionReconciliationClaim,
) error {
	delay := defaultReconciliationInterval
	if startNeedsExplicitRetry(reason) {
		delay = maxReconciliationBackoff
	}
	poll := uc.now().Add(delay)
	return uc.persistReconciliationTransition(
		ctx,
		row,
		model.ReconcilingRepaymentBatchStatus,
		row.FinancialCollectionPaymentID,
		row.SnapshotRevision,
		&poll,
		reason,
		claim,
		true,
	)
}

// scheduleAcceptedStart owns only the first Start response's local poll. A
// queue reservation or another authoritative observation may have superseded
// that response since observeStatus committed; this must not turn a valid FC
// acknowledgement into an HTTP conflict or overwrite the newer poll.
func (uc *UseCase) scheduleAcceptedStart(ctx context.Context, row repo.RepaymentBatchRow) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			current, err := batchesQ.LockByID(ctx, row.ID)
			if err != nil {
				return err
			}

			if current.Version != row.Version || current.Status.IsTerminal() ||
				current.Status == model.ManualReviewRepaymentBatchStatus ||
				current.Status == model.AccountingPendingRepaymentBatchStatus {
				// The newer row's reconciliation deadline or terminal evidence
				// wins. customerActionResult re-reads it before exposing a URL.
				return nil
			}

			delay := defaultReconciliationInterval
			if startNeedsExplicitRetry(current.LastReasonCode) {
				delay = maxReconciliationBackoff
			}
			now := uc.now()
			poll := now.Add(delay)
			_, err = batchesQ.Advance(
				ctx,
				current.ID,
				current.Version,
				model.ReconcilingRepaymentBatchStatus,
				current.FinancialCollectionPaymentID,
				current.SnapshotRevision,
				&poll,
				current.LastReasonCode,
				now,
				true,
			)
			return err
		})
	})
}

// validateAggregateObservation distinguishes the mutable FC lifecycle revision
// from the immutable accepted snapshot revision. Prepare has no lifecycle
// revision on the wire and is never passed through this status-only check.
func validateAggregateObservation(row repo.RepaymentBatchRow, result extcollection.Result) error {
	if result.AggregateRevision <= 0 || result.AggregateRevision < row.LastAggregateRevision {
		return cerr.Conflict(fmt.Errorf("stale or missing FC collection aggregate revision"))
	}
	return nil
}

// collectionConflictFinalizer records an exact notification's terminal Inbox
// outcome within the same transaction as its contradictory financial evidence.
// Polling does not own an Inbox and passes no finalizer.
type collectionConflictFinalizer func(context.Context, repo.Tx) error

func (uc *UseCase) observeStatus(ctx context.Context, row repo.RepaymentBatchRow, result extcollection.Result) (repo.RepaymentBatchRow, error) {
	return uc.observeStatusWithConflictFinalizer(ctx, row, result, nil)
}

func (uc *UseCase) observeStatusWithConflictFinalizer(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	result extcollection.Result,
	finalize collectionConflictFinalizer,
) (repo.RepaymentBatchRow, error) {
	row, err := uc.validateAndBindSnapshot(ctx, row, result)
	if err != nil {
		return row, err
	}

	var semanticErr error
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.LockByID(ctx, row.ID)
			if err != nil {
				return err
			}
			if err := validateCollectionSnapshotIdentity(current, result); err != nil {
				return err
			}
			if result.HasReversalEvidence() {
				row, semanticErr, err = uc.recordCollectionReversal(ctx, q, current, result)
				if err != nil {
					return err
				}

				if finalize != nil && errors.Is(semanticErr, errDurableCollectionReversalConflict) {
					return finalize(ctx, tx)
				}

				return nil
			}

			if err := validateAggregateObservation(current, result); err != nil {
				return err
			}

			row = current
			if result.AggregateRevision > current.LastAggregateRevision {
				observed, err := q.ObserveAggregate(ctx, current.ID, current.Version, result.AggregateRevision, uc.now())
				if err != nil {
					return err
				}
				row = observed
			}
			return err
		})
	})
	if err != nil {
		return row, err
	}

	return row, semanticErr
}
