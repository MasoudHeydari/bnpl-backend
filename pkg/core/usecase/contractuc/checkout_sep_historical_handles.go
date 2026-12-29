package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// attachRecoveredSepHistoricalHandles is a reconciliation-only fallback for
// a proven replacement response that can no longer be presented as a live
// customer-action session. It never invents success, rewrites the Contract's
// successful payment, or retries a new financial operation.
func (uc *UseCase) attachRecoveredSepHistoricalHandles(
	ctx context.Context,
	commandID uuid.UUID,
	contract model.Contract,
	attempt model.PaymentAttempt,
	replacement checkoutSepReplacementIntent,
	originalErr error,
) error {
	const op = "contractuc.UseCase.attachRecoveredSepHistoricalHandles"
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, uc.financialExecutions, commandID, checkoutSepReplacementOperation)
			if err != nil {
				return err
			}
			fingerprint, err := commandreceipt.Fingerprint(replacement)
			if err != nil {
				return err
			}
			if row.Fingerprint != fingerprint {
				return cerr.Conflict(fmt.Errorf("%s: replacement command differs", op))
			}
			var result extcheckoutpayment.CreateCheckoutPaymentResult
			if err := json.Unmarshal(row.Result, &result); err != nil {
				return cerr.InternalError(fmt.Errorf("%s: decode committed replacement: %w", op, err))
			}
			if result.AmountMinor != replacement.Request.Checkout.AmountMinor || result.Currency != replacement.Request.Checkout.Currency ||
				result.PaymentIntentID == replacement.Request.PreviousPaymentIntentID ||
				strings.TrimSpace(result.InvoiceID) == "" || strings.TrimSpace(result.PaymentIntentID) == "" ||
				strings.TrimSpace(result.PaymentAttemptID) == "" || strings.TrimSpace(result.PaymentSessionID) == "" {
				return cerr.Conflict(fmt.Errorf("%s: incomplete or conflicting committed replacement handles", op))
			}
			for _, handle := range []string{result.InvoiceID, result.PaymentIntentID, result.PaymentAttemptID, result.PaymentSessionID} {
				if strings.TrimSpace(handle) != handle || len(handle) > maxFinancialIdentifierLength {
					return cerr.Conflict(fmt.Errorf("%s: invalid committed replacement handle", op))
				}
			}

			if err := uc.lockActivationCustomer(ctx, tx, contract.ID); err != nil {
				return err
			}
			contractQ := uc.contract.Tx(tx)
			lockedContract, err := contractQ.LockByID(ctx, contract.ID)
			if err != nil {
				return err
			}
			attemptQ := uc.paymentAttempt.Tx(tx)
			locked, err := attemptQ.LockByIDWithItems(ctx, attempt.ID)
			if err != nil {
				return err
			}
			if locked.ContractID != lockedContract.ID || locked.RetryOfAttemptID == nil || *locked.RetryOfAttemptID != replacement.PredecessorID ||
				locked.ReplacementSepAdmissionCommandID == nil || *locked.ReplacementSepAdmissionCommandID != replacement.AdmissionCommandID ||
				optionalStringValue(lockedContract.FinancialInvoiceID) != result.InvoiceID {
				return cerr.Conflict(fmt.Errorf("%s: committed response does not match reserved debt and invoice", op))
			}
			if err := validateCheckoutSessionCreateCommand(replacement.Request.Checkout, lockedContract, locked); err != nil {
				return err
			}
			now := uc.clock.Now().UTC()
			enriched, err := attemptQ.EnrichFinancialPaymentIdentityIfAbsent(ctx, locked.ID, result.PaymentIntentID, &result.PaymentSessionID, &result.PaymentAttemptID, now)
			if err != nil {
				return err
			}
			if enriched.State == model.CreatedPaymentAttemptState || enriched.State == model.SubmittedPaymentAttemptState {
				_, err = attemptQ.MarkReconciliationRequired(ctx, enriched.ID, model.PaymentResultTimeoutPaymentReconciliationReason,
					enriched.FinancialPaymentAttemptID, enriched.FinancialPaidAt, now)
				return err
			}
			return nil
		})
	})
	if err != nil {
		return errors.Join(originalErr, err)
	}
	return nil
}
