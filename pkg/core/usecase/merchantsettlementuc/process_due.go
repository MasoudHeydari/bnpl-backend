package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"

	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessDue is the scheduled production/development payout path. It
// never uses the legacy Execute/Status adapter, even when FC is not configured.
func (uc *UseCase) ProcessDue(ctx context.Context, w *SettlementLifecycle) (ProcessResult, error) {
	var result ProcessResult
	if w == nil {
		result.NotSupported = true
		return result, nil
	}
	claimed, err := uc.claimDue(ctx)
	if err != nil {
		return result, fmt.Errorf("claim scheduled settlements: %w", err)
	}
	result.Claimed = len(claimed)
	var batchErr error
	for i, row := range claimed {
		if err := ctx.Err(); err != nil {
			// Graceful shutdown may leave several unstarted claims in this
			// batch. Relinquish them under the same CAS, without classifying
			// shutdown as a failed dependency. A crash or failed cleanup
			// still converges through ordinary lease expiry.
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			for _, unused := range claimed[i:] {
				released, releaseErr := uc.releaseOwnedClaim(cleanupCtx, unused)
				if released {
					result.Released++
				}

				batchErr = errors.Join(batchErr, releaseErr)
				if cleanupCtx.Err() != nil {
					break
				}
			}
			cancel()
			return result, errors.Join(batchErr, err)
		}
		if err := uc.dispatchSharedClaim(ctx, w, row, &result); err != nil {
			result.Unresolved++
			batchErr = errors.Join(batchErr, fmt.Errorf("dispatch settlement installment %s: %w", row.ID, err), uc.flagPermanentPayoutReview(ctx, row, err, &result))
		}
	}
	// Claim reconciliation separately. One malformed or unavailable payout
	// cannot starve the rest of the batch and no unknown status creates a new
	// financial command identity.
	var leased []model.MerchantSettlementInstallment
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			installmentQ := uc.installment.Tx(tx)
			leased, err = installmentQ.ClaimReconciliation(ctx, uc.clock.Now().UTC(), uc.settings.ReconcileDelay, uc.settings.BatchSize)
			return err
		})
	})
	if err != nil {
		return result, errors.Join(batchErr, fmt.Errorf("claim payout reconciliation: %w", err))
	}
	result.Reconciled = len(leased)
	for _, row := range leased {
		if err := ctx.Err(); err != nil {
			return result, errors.Join(batchErr, err)
		}
		var reconcileErr error
		if row.FinancialSettlementInstructionID == nil {
			reconcileErr = uc.recoverSharedDispatch(ctx, w, row, &result)
		} else {
			reconcileErr = uc.reconcileSharedPayout(ctx, w, row, &result)
		}
		if reconcileErr != nil {
			result.Unresolved++
			batchErr = errors.Join(batchErr, fmt.Errorf("reconcile settlement installment %s: %w", row.ID, reconcileErr), uc.flagPermanentPayoutReview(ctx, row, reconcileErr, &result))
		}
	}
	return result, batchErr
}

// payoutManualReviewReason classifies a known permanent restriction, never
// a financial outcome. Lease/refund races and temporary failures stay retryable.
func payoutManualReviewReason(err error) string {
	switch {
	case errors.Is(err, commandreceipt.ErrFinancialEvidenceConflict):
		return repo.MerchantSettlementResultMismatch
	case cerr.IsCode(err, cerr.CodeIdempotencyConflict):
		return repo.MerchantSettlementResultMismatch
	case cerr.IsCode(err, cerr.CodeInvalidArgument):
		return "manual_review_permanent_invalid_input"
	}
	var failure *extcheckoutpayment.ClassifiedFailure
	if errors.As(err, &failure) && failure.Class.RequiresOperationalIntervention() {
		return "manual_review_" + string(failure.Class)
	}
	if errors.Is(err, commandreceipt.ErrFinancialDispatchBudgetExhausted) {
		return "manual_review_retry_budget_exhausted"
	}
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return "manual_review_not_found"
	}
	return ""
}

// A dispatched or accepted payout retains a durable review reason on the
// exact row. Predispatch claims are handled atomically by their release CAS.
func (uc *UseCase) flagPermanentPayoutReview(ctx context.Context, row model.MerchantSettlementInstallment, err error, result *ProcessResult) error {
	reason := payoutManualReviewReason(err)
	if reason == "" {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var recorded bool
	err = uc.pool.Conn(cleanupCtx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var recordErr error
			installmentQ := uc.installment.Tx(tx)
			recorded, recordErr = installmentQ.RecordManualReview(ctx, row.ID, row.ClaimGeneration, row.ReconcileAttemptCount, reason)
			return recordErr
		})
	})
	if err == nil && recorded {
		result.ManualReview++
	}
	return err
}
