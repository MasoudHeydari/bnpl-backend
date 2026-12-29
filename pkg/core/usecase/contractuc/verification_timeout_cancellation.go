package contractuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// StartVerificationTimeoutCancellation starts the existing cancellation Saga
// for a persisted missed merchant deadline, without impersonating a customer
// or accepting a caller-supplied contract or refund amount. No FC RPC runs in
// this transaction. The Saga owns the durable command and receipt.
func (uc *UseCase) StartVerificationTimeoutCancellation(ctx context.Context, sessionID model.CheckoutSessionID) (bool, error) {
	var started bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		peek, err := uc.checkoutSession.Conn(conn).GetByID(ctx, sessionID)
		if err != nil {
			return err
		}
		if peek.CustomerID == nil || peek.ContractID == nil || peek.Status != model.CancellationPendingCheckoutSessionStatus {
			return nil
		}
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if _, err := uc.customerProfile.Tx(tx).LockByID(ctx, *peek.CustomerID); err != nil {
				return err
			}
			row, err := uc.contract.Tx(tx).LockByID(ctx, *peek.ContractID)
			if err != nil {
				return err
			}
			session, err := uc.checkoutSession.Tx(tx).LockByID(ctx, sessionID)
			if err != nil {
				return err
			}
			now := uc.clock.Now().UTC()
			if session.Status != model.CancellationPendingCheckoutSessionStatus ||
				session.ContractID == nil || *session.ContractID != row.ID ||
				session.CustomerID == nil || *session.CustomerID != row.CustomerID || row.CustomerID != *peek.CustomerID ||
				(session.PurchaseChannel != model.POSPurchaseChannel && session.PurchaseChannel != model.OnlinePurchaseChannel) ||
				session.PurchaseChannel != row.PurchaseChannel || session.VerificationDeadlineAt == nil ||
				session.CancellationPendingAt == nil || session.CancellationPendingAt.Before(*session.VerificationDeadlineAt) ||
				now.Before(*session.VerificationDeadlineAt) {
				return nil
			}
			if row.Status != model.ActiveContractStatus {
				return nil
			}
			if row.FinancialMerchantEntitlementID == nil {
				return nil
			}
			blocked, err := uc.paymentAttempt.Tx(tx).HasBlockingAttemptForContract(ctx, row.ID)
			if err != nil || blocked {
				return err
			}
			if active, err := uc.installment.Tx(tx).HasUnreleasedRepaymentClaims(ctx, row.ID); err != nil || active {
				return err
			}
			if _, err := uc.installment.Tx(tx).LockByContractID(ctx, row.ID); err != nil {
				return err
			}
			key := "merchant-verification-timeout:" + session.ID.String()
			fcKey := financialCoreCancellationIdempotencyKey(row.ID)
			reason := model.MerchantVerificationTimeoutContractCancellationReason
			input := CancelInput{ContractID: row.ID, Reason: reason, IdempotencyKey: key}
			// Preflight exactly the original recognition. The published automatic
			// FC slice is zero-upfront only; do not initiate automatic wallet movement.
			check := row
			check.CancellationFinancialCoreIdempotencyKey = &fcKey
			cmd, err := cancellationCommandTx(ctx, tx, uc.financialExecutions, check)
			if err != nil || cmd.Expected.UpfrontRefundMinor != 0 {
				return nil
			}
			fingerprint := cancellationRequestFingerprint(row.ID, row.CustomerID, reason, input.TenantID, input.ContextID)
			_, _, err = uc.startContractCancellationSagaTx(ctx, tx, row, input, fingerprint, key, fcKey, now)
			if err != nil {
				return fmt.Errorf("start verification timeout financing cancellation: %w", err)
			}
			started = true
			return nil
		})
	})
	if cerr.IsCode(err, cerr.CodeConflict) {
		return false, nil
	}
	return started, err
}
