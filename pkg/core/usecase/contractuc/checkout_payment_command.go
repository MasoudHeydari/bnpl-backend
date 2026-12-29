package contractuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// checkoutSessionCreateCommand returns the first immutable Create payload for
// an attempt. Recovery never rereads a changed payee or default provider.
func (uc *UseCase) checkoutSessionCreateCommand(
	ctx context.Context,
	contract model.Contract,
	attempt model.PaymentAttempt,
) (model.PaymentAttempt, extcheckoutpayment.CreateCheckoutPaymentInput, error) {
	if len(attempt.FinancialSessionCreateRequest) != 0 {
		request, err := decodeCheckoutSessionCreateCommand(contract, attempt)
		return attempt, request, err
	}

	if attempt.FinancialSessionCreateAttemptCount != 0 {
		return attempt, extcheckoutpayment.CreateCheckoutPaymentInput{}, checkoutSessionCreateCommandUnavailable()
	}

	customer, merchant, err := uc.loadCheckoutFinancialParties(ctx, contract)
	if err != nil {
		return attempt, extcheckoutpayment.CreateCheckoutPaymentInput{}, err
	}

	attempt, prepared, err := uc.ensureCheckoutCollectionObligation(ctx, contract, attempt, customer, merchant)
	if err != nil {
		return attempt, extcheckoutpayment.CreateCheckoutPaymentInput{}, err
	}

	payeeType, payeeID, err := extcheckoutpayment.CheckoutPayeeFromPrepare(prepared)
	if err != nil {
		return attempt, extcheckoutpayment.CreateCheckoutPaymentInput{}, financialCoreCheckoutPaymentUnavailableError(err)
	}

	request, err := uc.buildCheckoutPaymentInputFromAttempt(contract, attempt, customer.ExternalCustomerID, payeeType, payeeID)
	return attempt, request, err
}

func checkoutSessionCreateCommandUnavailable() error {
	const op = "contractuc.checkoutSessionCreateCommandUnavailable"
	return cerr.ServiceUnavailable(fmt.Errorf("%s: dispatched checkout attempt lacks the original immutable FC request", op))
}

func decodeCheckoutSessionCreateCommand(
	contract model.Contract,
	attempt model.PaymentAttempt,
) (extcheckoutpayment.CreateCheckoutPaymentInput, error) {
	const op = "contractuc.decodeCheckoutSessionCreateCommand"

	var request extcheckoutpayment.CreateCheckoutPaymentInput
	if err := json.Unmarshal(attempt.FinancialSessionCreateRequest, &request); err != nil {
		return request, cerr.InternalError(fmt.Errorf("%s: decode persisted checkout request: %w", op, err))
	}

	if err := validateCheckoutSessionCreateCommand(request, contract, attempt); err != nil {
		return request, err
	}

	return request, nil
}

// validateCheckoutSessionCreateCommand binds a request to the immutable
// local debt/obligation, not to a recalculated offer or current configuration.
func validateCheckoutSessionCreateCommand(
	request extcheckoutpayment.CreateCheckoutPaymentInput,
	contract model.Contract,
	attempt model.PaymentAttempt,
) error {
	const op = "contractuc.validateCheckoutSessionCreateCommand"

	amountMinor, err := model.AmountMinorInt64(attempt.AmountMinor)
	if err != nil {
		return err
	}

	if request.SourceType != financialSourceType || request.SourceID != contract.ID.String() ||
		request.SourceVersion == nil || *request.SourceVersion != 1 ||
		request.IdempotencyKey != attempt.IdempotencyKey ||
		attempt.ContractID != contract.ID || attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
		request.AmountMinor != amountMinor || attempt.AmountMinor != contract.PayableNowAmountMinor ||
		request.Currency != string(attempt.Currency) || attempt.Currency != contract.Currency ||
		request.CollectionObligationID == "" || request.CollectionObligationID != optionalStringValue(attempt.FinancialCollectionObligationID) ||
		request.PayerType != financialPayerType || strings.TrimSpace(request.PayerID) == "" ||
		strings.TrimSpace(request.PayeeType) == "" || !request.ProviderCodeFrozen ||
		request.SuccessReturnURL != strings.TrimSpace(optionalStringValue(attempt.SuccessReturnURL)) ||
		request.FailureReturnURL != strings.TrimSpace(optionalStringValue(attempt.FailureReturnURL)) ||
		request.CancelReturnURL != strings.TrimSpace(optionalStringValue(attempt.CancelReturnURL)) ||
		!request.ExpiresAt.Equal(contract.ExpiresAt) {
		return cerr.Conflict(fmt.Errorf("%s: checkout request does not match the original debt and obligation", op))
	}

	return nil
}
