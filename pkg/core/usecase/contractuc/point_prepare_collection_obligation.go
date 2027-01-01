package contractuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const pointPrepareCollectionOperation = "point.checkout.prepare_collection_obligation.v1"

// prepareCheckoutCollectionObligation journals the first Point Prepare
// dispatch before FC is called. Existing POS behavior and historical bound
// obligations keep their original read/replay path.
func (uc *UseCase) prepareCheckoutCollectionObligation(
	ctx context.Context,
	contract model.Contract,
	attempt model.PaymentAttempt,
	input extcheckoutpayment.PrepareCollectionObligationInput,
) (extcheckoutpayment.PrepareCollectionObligationResult, error) {
	const op = "contractuc.UseCase.prepareCheckoutCollectionObligation"
	if contract.PointCheckoutSessionID == nil || strings.TrimSpace(optionalStringValue(attempt.FinancialCollectionObligationID)) != "" {
		return uc.checkoutPaymentClient.PrepareCollectionObligation(ctx, input)
	}

	commandID := uuid.NewSHA1(contract.ID.UUID(), []byte(pointPrepareCollectionOperation))
	return commandreceipt.RunExclusive(
		ctx,
		uc.pool,
		uc.financialExecutions,
		commandreceipt.ExecutionRequest{
			CommandID:    commandID,
			Operation:    pointPrepareCollectionOperation,
			Intent:       input,
			Policy:       commandreceipt.ReplayExactIdempotent,
			Clock:        uc.clock,
			BindDispatch: uc.pointJournalFirstDispatchFence(commandID, contract),
		},
		func(ctx context.Context) (extcheckoutpayment.PrepareCollectionObligationResult, error) {
			result, err := uc.checkoutPaymentClient.PrepareCollectionObligation(ctx, input)
			if err != nil {
				return result, err
			}

			obligationID := strings.TrimSpace(result.CollectionObligationID)
			if obligationID == "" || len(obligationID) > maxFinancialIdentifierLength ||
				result.OutstandingAmountMinor != input.AmountMinor || result.Currency != input.Currency {
				return result, financialCoreCheckoutPaymentUnavailableError(fmt.Errorf("%s: financial core returned invalid collection obligation", op))
			}

			if _, _, err := extcheckoutpayment.CheckoutPayeeFromPrepare(result); err != nil {
				return result, financialCoreCheckoutPaymentUnavailableError(fmt.Errorf("%s: %w", op, err))
			}

			return result, nil
		},
	)
}
