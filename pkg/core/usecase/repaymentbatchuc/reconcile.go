package repaymentbatchuc

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Reconcile recovers from a lost Create response and applies only FC's
// posted result. It does not trust a browser callback or provider success.
func (uc *UseCase) Reconcile(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	return uc.reconcile(ctx, id, nil)
}

func (uc *UseCase) reconcile(ctx context.Context, id uuid.UUID, claim *repo.CollectionReconciliationClaim) (extcollection.Result, error) {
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
	fromCreate := false
	if row.FinancialCollectionPaymentID != nil && *row.FinancialCollectionPaymentID != "" {
		result, err = uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	} else {
		result, err = uc.financial.GetBySource(ctx, row.ID)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			if createNeedsExplicitRetry(row.LastReasonCode) {
				review := extcheckout.NewFailure(
					extcheckout.FailureClass(strings.TrimPrefix(*row.LastReasonCode, "create_")), createReviewError(),
				)
				return extcollection.Result{}, errors.Join(err, review, uc.recordCreateFailure(ctx, row, review, claim))
			}

			// Crash-safe recovery when BNPL committed its immutable snapshot
			// before it could send Create. FC source lookup proved there is
			// no accepted snapshot; replay the EXACT same source and key,
			// never a new batch or a different payment.
			result, err = uc.executeCreate(ctx, row, claim, false)
			if errors.Is(err, commandreceipt.ErrExecutionInProgress) || errors.Is(err, errReconciliationClaimSuperseded) {
				return extcollection.Result{}, nil
			}
			fromCreate = true
		}
	}

	if err != nil {
		if fromCreate {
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

	return uc.applyCollectionObservation(ctx, row, plan, result, claim)
}

// applyCollectionObservation consumes the full status returned by Create or
// read-only Get. No separate first Start or Release command can be dispatched.
func (uc *UseCase) applyCollectionObservation(ctx context.Context, row repo.RepaymentBatchRow, plan collectionpayment.Plan, result extcollection.Result, claim *repo.CollectionReconciliationClaim) (extcollection.Result, error) {
	row, err := uc.observeStatus(ctx, row, result)
	if err != nil {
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
		return result, nil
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
		// Neither status establishes the FC reservation retirement receipt.
		// Keep the claim and observe; SEP admission remains independently authorized.
		return result, uc.scheduleReconciliationObservation(ctx, row, row.LastReasonCode, claim)
	}

	next := model.ReconcilingRepaymentBatchStatus
	switch result.Status {
	case extcollection.AccountingPending:
		next = model.AccountingPendingRepaymentBatchStatus
	case extcollection.Starting:
		next = model.StartingRepaymentBatchStatus
	case extcollection.RequiresCustomerAction:
		next = model.RequiresActionRepaymentBatchStatus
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
