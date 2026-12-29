package financialcorepaymentresultuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	financialCoreBNPLSourceService = "bnpl-core"
	financialCoreBNPLContractType  = "bnpl_contract"
)

// resolveAuthoritativeCheckoutResult converts an inbound notification into the
// latest authoritative Financial Core state before BNPL mutates contract or
// installment state. The inbound event is a wake-up/correlation signal only.
func (uc *UseCase) resolveAuthoritativeCheckoutResult(
	ctx context.Context,
	input ProcessInput,
) (ProcessInput, error) {
	const op = "financialcorepaymentresultuc.UseCase.resolveAuthoritativeCheckoutResult"

	paymentIntentID := strings.TrimSpace(input.PaymentIntentID)
	if paymentIntentID == "" {
		return ProcessInput{}, cerr.InvalidArgument(errors.New("financial payment intent id is required for authoritative checkout lookup"))
	}

	var attempt model.PaymentAttempt
	var contract model.Contract
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var loadErr error
		paymentAttemptQ := uc.paymentAttempt.Conn(conn)
		// Keep a missing intent retryable: Financial Core can emit the result
		// before BNPL durably persists the CreateCheckoutPayment response.
		// The Kafka consumer leaves the offset uncommitted in that case.
		attempt, loadErr = paymentAttemptQ.GetByFinancialPaymentIntentID(ctx, paymentIntentID)
		if loadErr != nil {
			return loadErr
		}

		// First reject malformed ownership and source information. An unrelated
		// inbound contract need not be queried.
		if attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
			attempt.ContractID.IsZero() || (!input.ContractID.IsZero() && input.ContractID != attempt.ContractID) {
			return nil
		}

		contractQ := uc.contract.Conn(conn)
		contract, loadErr = contractQ.GetByID(ctx, attempt.ContractID)

		return loadErr
	})
	if err != nil {
		return ProcessInput{}, err
	}

	if attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: payment intent is not a checkout-first-installment attempt", op),
		)
	}

	// The stored PaymentAttempt is the authoritative BNPL correlation for
	// checkout. A Kafka event may omit contract_id; leaving it empty skips the
	// customer -> contract -> installment settlement lock in Process.
	if attempt.ContractID.IsZero() {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: checkout payment attempt has no contract", op),
		)
	}
	if !input.ContractID.IsZero() && input.ContractID != attempt.ContractID {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: inbound contract conflicts with the payment attempt", op),
		)
	}
	if input.SourceType != "" && !strings.EqualFold(strings.TrimSpace(input.SourceType), financialCoreBNPLContractType) {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: invalid checkout payment source type", op),
		)
	}
	if input.SourceID != "" && strings.TrimSpace(input.SourceID) != attempt.ContractID.String() {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: inbound payment source conflicts with the payment attempt contract", op),
		)
	}

	sourceVersion := int64(1)
	status, err := uc.checkoutPaymentClient.GetPaymentStatus(ctx, extcheckoutpayment.GetPaymentStatusInput{
		SourceType:       financialCoreBNPLContractType,
		SourceID:         attempt.ContractID.String(),
		SourceVersion:    &sourceVersion,
		PaymentIntentID:  paymentIntentID,
		PaymentAttemptID: attempt.FinancialPaymentAttemptID,
	})
	if err != nil {
		return ProcessInput{}, err
	}

	if strings.TrimSpace(status.PaymentIntentID) != paymentIntentID {
		return ProcessInput{}, cerr.Conflict(
			fmt.Errorf("%s: Financial Core returned a different payment intent id", op),
		)
	}

	if status.ReceiptFirstAccounting != nil {
		return checkoutAccountingInput(input, attempt, status)
	}

	if checkoutPositiveWithoutAccounting(status) {
		if status.PaymentAttemptID != nil && *status.PaymentAttemptID != storedPaymentIdentifier(attempt.FinancialPaymentAttemptID) {
			return ProcessInput{}, cerr.Conflict(fmt.Errorf("%s: selected positive attempt conflicts", op))
		}
		if err := uc.recordCheckoutPositiveEvidence(ctx, attempt); err != nil {
			return ProcessInput{}, err
		}
		return ProcessInput{}, fmt.Errorf("%s: %w (positive evidence awaiting accounting)", op, ErrPaymentStillInFlight)
	}

	if attempt.FinancialAccountingReceiptID != nil || (attempt.FinancialPositiveObservedAt != nil && status.Status != extcheckoutpayment.SucceededPaymentStatus) {
		// Absence of a previously committed receipt is not proof of failure.
		return ProcessInput{}, fmt.Errorf("%s: %w (recorded accounting evidence omitted)", op, ErrPaymentStillInFlight)
	}

	if err := validateCheckoutAttemptObservation(attempt, status); err != nil {
		return ProcessInput{}, err
	}

	// Use the persisted relation for checkout payment-result serialization.
	// Do not trust the optional contract_id supplied by a Kafka producer.
	input.ContractID = attempt.ContractID
	reported := input.reportedCheckoutIdentity()
	input.checkoutReportedIdentity = &reported
	identity, identityErr := resolveCheckoutPaymentIdentity(input, attempt, contract)
	if identityErr == nil {
		input.applyCheckoutIdentity(identity)
	}

	// Non-success event hints used to contribute to the v1 envelope hash.
	// Retain them only there, not in the normalized authoritative result.
	if status.Status != extcheckoutpayment.SucceededPaymentStatus {
		input.checkoutReportedMoney = &checkoutReportedMoney{
			amount:   input.PaidAmountMinor,
			currency: input.Currency,
			paidAt:   input.PaidAt,
		}
	}

	// Take monetary values only from Financial Core, not the wake-up payload.
	input.PaidAmountMinor = 0
	input.Currency = ""
	input.PaidAt = time.Time{}

	switch status.Status {
	case extcheckoutpayment.RequiresActionPaymentStatus, extcheckoutpayment.ProcessingPaymentStatus:
		return ProcessInput{}, fmt.Errorf("%s: %w (%s)", op, ErrPaymentStillInFlight, status.Status)

	case extcheckoutpayment.SucceededPaymentStatus:
		if status.AmountMinor <= 0 {
			return ProcessInput{}, cerr.InternalError(fmt.Errorf("%s: successful Financial Core payment amount is invalid", op))
		}

		if status.CompletedAt.IsZero() {
			return ProcessInput{}, cerr.InternalError(fmt.Errorf("%s: successful Financial Core payment completed_at is missing", op))
		}

		input.PaymentStatus = model.SucceededFinancialPaymentResultStatus
		input.PaidAmountMinor = uint64(status.AmountMinor)
		input.Currency = model.Currency(strings.TrimSpace(status.Currency))
		input.PaidAt = status.CompletedAt.UTC()

	case extcheckoutpayment.FailedPaymentStatus, extcheckoutpayment.ExpiredPaymentStatus:
		input.PaymentStatus = model.FailedFinancialPaymentResultStatus
		if status.Status == extcheckoutpayment.ExpiredPaymentStatus {
			failureCode := "expired"
			input.FailureCode = &failureCode
		}

	case extcheckoutpayment.CanceledPaymentStatus:
		input.PaymentStatus = model.CanceledFinancialPaymentResultStatus

	default:
		return ProcessInput{}, fmt.Errorf("%s: unsupported authoritative checkout payment status %q", op, status.Status)
	}

	return input, nil
}
