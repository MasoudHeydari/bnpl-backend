package financialcorepaymentresultuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SyncCheckoutAfterRetryablePaymentTerminal applies the same terminal policy
// as the payment-result path. In particular, Point purchases must recheck the
// exact claim, all attempts, and the payment deadline before reopening.
// Run in the attempt transaction after LockSettlementAttemptOnTx.
func (uc *UseCase) SyncCheckoutAfterRetryablePaymentTerminal(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	now time.Time,
) error {
	contractQ := uc.contract.Tx(tx)
	contract, err := contractQ.GetByID(ctx, contractID)
	if err != nil {
		return err
	}

	return uc.applyCheckoutTerminalFailure(ctx, tx, contract, now)
}

// SyncCheckoutAfterPaymentPendingCanceled aligns the hosted CheckoutSession after
// a payment_pending contract was safely terminated locally (not after a mere
// PaymentAttempt cancellation). Prefer SyncCheckoutAfterRetryablePaymentTerminal
// when only the attempt ended and the purchase may continue.
func (uc *UseCase) SyncCheckoutAfterPaymentPendingCanceled(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	now time.Time,
) error {
	return uc.checkoutSessionUC.ApplyPaymentPendingContractCanceled(ctx, tx, contractID, now)
}
