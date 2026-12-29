package financialcorepaymentresultuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func checkoutPositiveWithoutAccounting(status extcheckoutpayment.GetPaymentStatusResult) bool {
	if status.Status == extcheckoutpayment.SucceededPaymentStatus || status.ReceiptFirstAccounting != nil {
		return false
	}
	return storedPaymentIdentifier(status.SuccessfulAttemptID) != "" ||
		(status.AttemptFinality != nil && *status.AttemptFinality == extcheckoutpayment.SucceededRecordedAttemptFinality) ||
		(status.AttemptStatus != nil && *status.AttemptStatus == extcheckoutpayment.SucceededAttemptStatus)
}

// recordCheckoutPositiveEvidence preserves the debt-level fence under the
// existing customer/contract lock, before returning StillInFlight. It does not
// infer a terminal or accounted financial result.
func (uc *UseCase) recordCheckoutPositiveEvidence(ctx context.Context, selected model.PaymentAttempt) error {
	const op = "financialcorepaymentresultuc.UseCase.recordCheckoutPositiveEvidence"
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if err := uc.LockSettlementCustomerOnTx(ctx, tx, selected.ContractID); err != nil {
				return err
			}
			contractQ := uc.contract.Tx(tx)
			if _, err := contractQ.LockByID(ctx, selected.ContractID); err != nil {
				return err
			}
			q := uc.paymentAttempt.Tx(tx)
			locked, err := q.LockByID(ctx, selected.ID)
			if err != nil {
				return err
			}
			if locked.ContractID != selected.ContractID || locked.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
				storedPaymentIdentifier(locked.FinancialPaymentIntentID) != storedPaymentIdentifier(selected.FinancialPaymentIntentID) ||
				storedPaymentIdentifier(locked.FinancialPaymentAttemptID) != storedPaymentIdentifier(selected.FinancialPaymentAttemptID) {
				return cerr.Conflict(fmt.Errorf("%s: selected attempt changed", op))
			}
			return q.RecordCheckoutPositiveEvidence(ctx, locked.ID, uc.clock.Now().UTC())
		})
	})
}
