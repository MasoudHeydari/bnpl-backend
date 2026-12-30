package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Reconcile recovers from a lost Prepare/Start response and applies only FC's
// posted result. It does not trust a browser callback or provider success.
func (uc *UseCase) Reconcile(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	row, err := uc.load(ctx, id)
	if err != nil {
		return extcollection.Result{}, err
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
				return extcollection.Result{}, errors.Join(err, uc.recordPrepareFailure(ctx, row, prepareReviewError()))
			}

			// Crash-safe recovery when BNPL committed its immutable snapshot
			// before it could send Prepare. FC source lookup proved there is
			// no accepted snapshot; replay the EXACT same source and key,
			// never a new batch or a different payment.
			result, err = uc.financial.Prepare(ctx, plan, row.IdempotencyKey)
			fromPrepare = true
		}
	}

	if err != nil {
		if fromPrepare {
			return extcollection.Result{}, errors.Join(err, uc.recordPrepareFailure(ctx, row, err))
		}

		if row.Status != model.PostedRepaymentBatchStatus {
			err = errors.Join(err, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil))
		}

		return extcollection.Result{}, err
	}

	if fromPrepare {
		row, err = uc.validateAndBindSnapshot(ctx, row, result)
	} else {
		row, err = uc.observeStatus(ctx, row, result)
	}
	if err != nil {
		if fromPrepare {
			return extcollection.Result{}, errors.Join(err, uc.recordPrepareFailure(ctx, row, extcheckout.NewFailure(extcheckout.FailureClassPermanentConflict, err)))
		}

		return extcollection.Result{}, err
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

	if result.Status == extcollection.Released {
		return result, uc.recordReleased(ctx, row, result)
	}
	if collectionNeverBound(result) && row.SnapshotExpiresAt != nil && !uc.now().Before(*row.SnapshotExpiresAt) {
		return uc.releaseUnstarted(ctx, row, result)
	}
	if result.Status == extcollection.Prepared && row.StartIdempotencyKey != nil && collectionNeverBound(result) {
		// The remote snapshot is still readable, but a definitive dependency
		// refusal requires operational repair and explicit same-key retry.
		// Retain the claim and continue observation; do not loop Start RPCs.
		if startNeedsExplicitRetry(row.LastReasonCode) {
			return result, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, row.LastReasonCode)
		}
		// An exact previously authorized Start may be replayed, but never
		// after the immutable acceptance expiry.
		command, err := startCommandFromRow(row)
		if err != nil {
			return extcollection.Result{}, err
		}
		started, err := uc.executeStart(ctx, row, command, false)
		if err != nil {
			if errors.Is(err, commandreceipt.ErrExecutionInProgress) || errors.Is(err, errStartRequiresExplicitRetry) {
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
	}

	if result.Status == extcollection.Prepared && row.StartIdempotencyKey == nil {
		// The initial response may have been lost before the error handler
		// scheduled reconciliation. No customer Start intent exists; bind
		// FC's accepted identity and let the user proceed without recharging.
		err = uc.persistTransition(ctx, row, model.PreparedRepaymentBatchStatus,
			&result.CollectionPaymentID, result.SnapshotRevision, row.SnapshotExpiresAt, nil)
		return result, err
	}

	if result.IsAuthoritativelySettled() {
		err = uc.reconcileAuthoritativePosting(ctx, row, plan, result)
		if err != nil {
			return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliation(ctx, row, &result.CollectionPaymentID, result.SnapshotRevision, nil))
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
				return result, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
			}
		}
		// Only a conclusive provider non-payment AND FC NOT_POSTED releases
		// claims. Expiry with an unknown provider attempt is not final.
		// A processor timeout must never authorize recharging this customer.
		if result.PostingOutcome != extcollection.NotPosted ||
			result.ProviderOutcome != extcollection.ProviderFailed {
			return extcollection.Result{}, errors.Join(fmt.Errorf("FC terminal payment is not conclusively unposted"), uc.scheduleReconciliation(ctx, row, &result.CollectionPaymentID, result.SnapshotRevision, nil))
		}
		next := model.FailedRepaymentBatchStatus
		if result.Status == extcollection.Expired {
			next = model.ExpiredRepaymentBatchStatus
		}

		err = uc.finishTerminal(ctx, row, next, result)
		return result, err
	}

	// FC bank reversal is a separate authoritative reversal workflow, not
	// another successful payment and not an instruction to erase the first
	// posting. Retain claims for manual investigation until reversal handling
	// can atomically correct the BNPL-side credit projection.
	if result.Status == extcollection.BankReversed ||
		result.ProviderOutcome == extcollection.ProviderReversed {
		next := model.ManualReviewRepaymentBatchStatus
		return result, uc.persistTransition(ctx, row, next,
			&result.CollectionPaymentID, result.SnapshotRevision, nil, nil)
	}

	next := model.ReconcilingRepaymentBatchStatus
	if result.Status == extcollection.AccountingPending {
		next = model.AccountingPendingRepaymentBatchStatus
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	err = uc.persistTransition(ctx, row, next, &result.CollectionPaymentID, result.SnapshotRevision, &poll, row.LastReasonCode)
	return result, err
}
