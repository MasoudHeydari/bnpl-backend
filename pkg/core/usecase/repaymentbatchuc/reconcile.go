package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Reconcile recovers from a lost Prepare/Start response and applies only FC's
// posted result. It does not trust a browser callback or provider success.
func (uc *UseCase) Reconcile(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	return uc.reconcile(ctx, id, nil)
}

func (uc *UseCase) reconcile(ctx context.Context, id uuid.UUID, claim *repo.CollectionReconciliationClaim) (extcollection.Result, error) {
	const op = "repaymentbatchuc.UseCase.reconcile"

	row, err := uc.load(ctx, id)
	if err != nil {
		return extcollection.Result{}, err
	}

	if claim != nil && !claim.Matches(row) {
		return extcollection.Result{}, nil
	}

	if row.Status.IsTerminal() && row.Status != model.PostedRepaymentBatchStatus {
		return extcollection.Result{}, nil
	}

	plan, err := planFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}

	var result extcollection.Result
	fromPrepare := false
	if row.FinancialCollectionPaymentID != nil && *row.FinancialCollectionPaymentID != "" {
		result, err = uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	} else {
		result, err = uc.financial.GetBySource(ctx, row.ID)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			if prepareNeedsExplicitRetry(row.LastReasonCode) {
				review := extcheckout.NewFailure(
					extcheckout.FailureClass(strings.TrimPrefix(*row.LastReasonCode, "prepare_")), prepareReviewError(),
				)
				return extcollection.Result{}, errors.Join(err, review, uc.recordPrepareFailure(ctx, row, review, claim))
			}

			// Crash-safe recovery when BNPL committed its immutable snapshot
			// before it could send Prepare. FC source lookup proved there is
			// no accepted snapshot; replay the EXACT same source and key,
			// never a new batch or a different payment.
			result, err = uc.executePrepare(ctx, row, plan, claim)
			if errors.Is(err, commandreceipt.ErrExecutionInProgress) || errors.Is(err, errReconciliationClaimSuperseded) {
				return extcollection.Result{}, nil
			}
			fromPrepare = true
		}
	}

	if err != nil {
		if fromPrepare {
			return extcollection.Result{}, err
		}

		if row.Status != model.PostedRepaymentBatchStatus && !isCollectionReversalReview(row) {
			err = errors.Join(err, uc.scheduleReconciliationFailure(
				ctx,
				row,
				row.FinancialCollectionPaymentID,
				row.SnapshotRevision,
				nil,
				claim,
			))
		}

		return extcollection.Result{}, err
	}

	if fromPrepare {
		accepted, bindErr := uc.validateAndBindSnapshot(ctx, row, result)
		if bindErr == nil {
			row = accepted
		}
		err = bindErr
	} else {
		row, err = uc.observeStatus(ctx, row, result)
	}
	if err != nil {
		if fromPrepare {
			cause := prepareAcceptanceFailure(err)
			return extcollection.Result{}, errors.Join(err, cause, uc.recordPrepareFailure(ctx, row, cause, claim))
		}

		return extcollection.Result{}, err
	}

	// Reversal observation and any review marker were committed with the
	// revision under the batch lock. Never use it to dispatch money or to
	// clear the review based solely on a later non-reversal status.
	if result.HasReversalEvidence() {
		return result, nil
	}

	// An explicit observation of a posted collection checks the immutable
	// accounting evidence, not another money movement. A non-definitive
	// observation does not erase prior posting or release exposure again.
	if row.Status == model.PostedRepaymentBatchStatus {
		if result.IsAuthoritativelySettled() {
			return result, uc.reconcileAuthoritativePosting(ctx, row, plan, result)
		}
		return result, nil
	}

	if isCollectionReversalReview(row) && !result.IsAuthoritativelySettled() {
		return result, nil
	}

	if result.Status == extcollection.Released {
		return result, uc.recordReleased(ctx, row, result)
	}
	if collectionNeverBound(result) && row.SnapshotExpiresAt != nil && !uc.now().Before(*row.SnapshotExpiresAt) {
		return uc.releaseUnstarted(ctx, row, result, claim)
	}
	if result.Status == extcollection.Prepared && row.StartIdempotencyKey != nil && collectionNeverBound(result) {
		// The remote snapshot is still readable, but a definitive dependency
		// refusal requires operational repair and explicit same-key retry.
		// Retain the claim and continue observation; do not loop Start RPCs.
		if startNeedsExplicitRetry(row.LastReasonCode) {
			return result, uc.scheduleReconciliationObservation(ctx, row, row.LastReasonCode, claim)
		}
		// An exact previously authorized Start may be replayed, but never
		// after the immutable acceptance expiry.
		command, err := startCommandFromRow(row)
		if err != nil {
			return extcollection.Result{}, err
		}
		started, err := uc.executeStart(
			ctx,
			row,
			command,
			false,
			claim,
		)
		if err != nil {
			if errors.Is(err, commandreceipt.ErrExecutionInProgress) || errors.Is(err, errStartRequiresExplicitRetry) || errors.Is(err, errReconciliationClaimSuperseded) {
				// The current dispatch or its definitive rejection owns the
				// durable schedule. This read-only worker must not overwrite it.
				return result, nil
			}

			return extcollection.Result{}, err
		}

		result = started
		row, err = uc.observeStatus(ctx, row, result)
		if err != nil {
			return extcollection.Result{}, err
		}

		if result.HasReversalEvidence() || (isCollectionReversalReview(row) && !result.IsAuthoritativelySettled()) {
			return result, nil
		}
	}

	if result.Status == extcollection.Prepared && row.StartIdempotencyKey == nil {
		// The initial response may have been lost before the error handler
		// scheduled reconciliation. No customer Start intent exists; bind
		// FC's accepted identity and let the user proceed without recharging.
		err = uc.persistReconciliationTransition(
			ctx,
			row,
			model.PreparedRepaymentBatchStatus,
			&result.CollectionPaymentID,
			result.SnapshotRevision,
			row.SnapshotExpiresAt,
			nil,
			claim,
			true,
		)
		return result, err
	}

	if result.IsAuthoritativelySettled() {
		err = uc.reconcileAuthoritativePosting(ctx, row, plan, result)
		if err != nil {
			if isCollectionReversalReview(row) {
				// A failed review must not replace its durable marker or
				// re-enter the ordinary financial dispatch queue.
				return extcollection.Result{}, err
			}

			return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliationFailure(
				ctx,
				row,
				&result.CollectionPaymentID,
				result.SnapshotRevision,
				nil,
				claim,
			))
		}

		return result, nil
	}

	if result.Status == extcollection.Failed || result.Status == extcollection.Expired {
		// A failed SEP predecessor may still be eligible for recovery or
		// explicit replacement; never release an unresolved technical claim.
		if row.StartIdempotencyKey != nil {
			command, err := startCommandFromRow(row)
			if err != nil {
				return extcollection.Result{}, err
			}
			if command.Provider == "sep" {
				return result, uc.scheduleReconciliationObservation(ctx, row, row.LastReasonCode, claim)
			}
		}
		// Only a conclusive provider non-payment AND FC NOT_POSTED releases
		// claims. Expiry with an unknown provider attempt is not final.
		// A processor timeout must never authorize recharging this customer.
		if result.PostingOutcome != extcollection.NotPosted ||
			result.ProviderOutcome != extcollection.ProviderFailed {
			return extcollection.Result{}, errors.Join(fmt.Errorf("%s: FC terminal payment is not conclusively unposted", op), uc.scheduleReconciliationFailure(
				ctx,
				row,
				&result.CollectionPaymentID,
				result.SnapshotRevision,
				nil,
				claim,
			))
		}
		next := model.FailedRepaymentBatchStatus
		if result.Status == extcollection.Expired {
			next = model.ExpiredRepaymentBatchStatus
		}

		err = uc.finishTerminal(ctx, row, next, result)
		return result, err
	}

	next := model.ReconcilingRepaymentBatchStatus
	if result.Status == extcollection.AccountingPending {
		next = model.AccountingPendingRepaymentBatchStatus
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	err = uc.persistReconciliationTransition(
		ctx,
		row,
		next,
		&result.CollectionPaymentID,
		result.SnapshotRevision,
		&poll,
		row.LastReasonCode,
		claim,
		true,
	)
	return result, err
}
