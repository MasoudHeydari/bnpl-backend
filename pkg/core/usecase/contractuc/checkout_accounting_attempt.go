package contractuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// activationCheckoutAttempt selects the target of the economic application.
// A committed receipt may belong to an older, superseded technical attempt.
func (uc *UseCase) activationCheckoutAttempt(
	ctx context.Context,
	q repo.PaymentAttemptTxQueryer,
	contractRow model.Contract,
	input ActivateFromFinancialCorePaymentResultInput,
) (model.PaymentAttempt, error) {
	const op = "contractuc.UseCase.activationCheckoutAttempt"
	if input.AccountingReceiptID == nil {
		return q.GetByContractIDAndPurposeWithItems(ctx, contractRow.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
	}

	attempt, err := q.GetByFinancialPaymentIntentIDWithItems(ctx, input.PaymentIntentID)
	if err != nil {
		return model.PaymentAttempt{}, err
	}
	if attempt.ContractID != contractRow.ID || attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
		attempt.FinancialAccountingReceiptID == nil || *attempt.FinancialAccountingReceiptID != *input.AccountingReceiptID ||
		attempt.FinancialAccountedAt == nil || !attempt.FinancialAccountedAt.Truncate(time.Microsecond).Equal(input.PaidAt.Truncate(time.Microsecond)) {
		return model.PaymentAttempt{}, newReconciliationError(
			model.PaymentReferenceMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: exact persisted accounting receipt required", op),
		)
	}

	return attempt, nil
}
