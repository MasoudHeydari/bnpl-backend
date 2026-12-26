package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"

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
	for _, row := range claimed {
		if err := ctx.Err(); err != nil {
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
			leased, err = uc.installment.Tx(tx).ClaimReconciliation(ctx, uc.clock.Now().UTC(), uc.settings.ReconcileDelay, uc.settings.BatchSize)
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

// A classified permanent rejection is retained and immediately made visible for
// review. It is not proof of non-settlement or permission for replacement.
func (uc *UseCase) flagPermanentPayoutReview(ctx context.Context, row model.MerchantSettlementInstallment, err error, result *ProcessResult) error {
	var failure *extcheckoutpayment.ClassifiedFailure
	if !errors.As(err, &failure) || !failure.Class.RequiresOperationalIntervention() {
		return nil
	}
	result.ManualReview++
	return uc.recordReconciliationMismatch(ctx, row)
}
