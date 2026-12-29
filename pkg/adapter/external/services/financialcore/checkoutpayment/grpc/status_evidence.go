package grpc

import (
	"fmt"

	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// mapV10PaymentStatusEvidence preserves Proto presence for new evidence.
// Unknown values fail closed rather than becoming negative evidence.
func mapV10PaymentStatusEvidence(response *paymentv1.GetPaymentStatusResponse, result *extcheckoutpayment.GetPaymentStatusResult) error {
	const op = "grpc.mapV10PaymentStatusEvidence"

	result.PaymentAttemptID = response.PaymentAttemptId
	result.RetryAllowed = response.RetryAllowed
	result.SuccessfulAttemptID = response.SuccessfulAttemptId

	if response.AttemptFinality != nil {
		var value extcheckoutpayment.AttemptFinality
		switch *response.AttemptFinality {
		case paymentv1.CheckoutAttemptFinality_CHECKOUT_ATTEMPT_FINALITY_PENDING:
			value = extcheckoutpayment.PendingAttemptFinality

		case paymentv1.CheckoutAttemptFinality_CHECKOUT_ATTEMPT_FINALITY_RECONCILIATION_REQUIRED:
			value = extcheckoutpayment.ReconciliationRequiredAttemptFinality

		case paymentv1.CheckoutAttemptFinality_CHECKOUT_ATTEMPT_FINALITY_SUCCEEDED_RECORDED:
			value = extcheckoutpayment.SucceededRecordedAttemptFinality

		default:
			return fmt.Errorf("%s: unsupported present attempt finality", op)
		}
		result.AttemptFinality = &value
	}

	if response.AttemptStatus != nil {
		var value extcheckoutpayment.AttemptStatus
		switch *response.AttemptStatus {
		case paymentv1.CheckoutAttemptStatus_CHECKOUT_ATTEMPT_STATUS_STARTED:
			value = extcheckoutpayment.StartedAttemptStatus

		case paymentv1.CheckoutAttemptStatus_CHECKOUT_ATTEMPT_STATUS_SUCCEEDED:
			value = extcheckoutpayment.SucceededAttemptStatus

		case paymentv1.CheckoutAttemptStatus_CHECKOUT_ATTEMPT_STATUS_FAILED:
			value = extcheckoutpayment.FailedAttemptStatus

		case paymentv1.CheckoutAttemptStatus_CHECKOUT_ATTEMPT_STATUS_CANCELLED:
			value = extcheckoutpayment.CanceledAttemptStatus

		default:
			return fmt.Errorf("%s: unsupported present attempt status", op)
		}
		result.AttemptStatus = &value
	}

	if timestamp := response.GetAttemptCompletedAt(); timestamp != nil {
		if err := timestamp.CheckValid(); err != nil {
			return fmt.Errorf("%s: invalid attempt completion timestamp: %w", op, err)
		}

		value := timestamp.AsTime().UTC()
		result.AttemptCompletedAt = &value
	}

	if raw := response.GetSepRetryAdmission(); raw != nil {
		admission, err := mapSepRetryAdmission(raw)
		if err != nil {
			return err
		}

		if result.PaymentAttemptID != nil && *result.PaymentAttemptID != admission.PreviousPaymentAttemptID {
			return fmt.Errorf("%s: admission does not match selected predecessor", op)
		}

		if err := admission.Validate(result.PaymentIntentID, admission.PreviousPaymentAttemptID, admission.Mode); err != nil {
			return fmt.Errorf("%s: invalid admission evidence: %w", op, err)
		}

		result.SepRetryAdmission = &admission
	}

	if raw := response.GetReceiptFirstAccounting(); raw != nil {
		accountedAt := raw.GetAccountedAt()
		if accountedAt == nil || raw.GetAccountedAmount() == nil {
			return fmt.Errorf("%s: receipt lacks accounting amount or time", op)
		}

		if err := accountedAt.CheckValid(); err != nil {
			return fmt.Errorf("%s: invalid accounting timestamp: %w", op, err)
		}

		receipt := extcheckoutpayment.ReceiptFirstAccounting{
			ReceiptID: raw.GetReceiptId(), AppliedPaymentIntentID: raw.GetAppliedPaymentIntentId(),
			AppliedPaymentAttemptID: raw.GetAppliedPaymentAttemptId(),
			AmountMinor:             raw.GetAccountedAmount().GetAmountMinor(),
			Currency:                model.Currency(raw.GetAccountedAmount().GetCurrency()), AccountedAt: accountedAt.AsTime().UTC(),
		}
		if err := receipt.Validate(); err != nil {
			return fmt.Errorf("%s: invalid receipt-first evidence: %w", op, err)
		}

		result.ReceiptFirstAccounting = &receipt
	}

	return nil
}

// mapSepRetryAdmission only decodes the common admission shape. The caller
// validates the exact previous intent, attempt and mode against its command.
func mapSepRetryAdmission(raw *paymentv1.SepRetryAdmission) (model.SepRetryAdmission, error) {
	const op = "grpc.mapSepRetryAdmission"

	if raw == nil || raw.GetAcceptedAt() == nil {
		return model.SepRetryAdmission{}, fmt.Errorf("%s: admission or accepted_at missing", op)
	}

	if err := raw.GetAcceptedAt().CheckValid(); err != nil {
		return model.SepRetryAdmission{}, fmt.Errorf("%s: invalid accepted_at: %w", op, err)
	}

	admission := model.SepRetryAdmission{
		ID: raw.GetAdmissionId(), PreviousPaymentAttemptID: raw.GetPreviousPaymentAttemptId(),
		AcceptedAt:                 raw.GetAcceptedAt().AsTime().UTC(),
		ReplacementPaymentIntentID: raw.ReplacementPaymentIntentId, ReplacementPaymentAttemptID: raw.ReplacementPaymentAttemptId,
	}
	switch raw.GetRetryMode() {
	case paymentv1.SepRetryMode_SEP_RETRY_MODE_NEVER_DISPATCHED:
		admission.Mode = model.SepRetryNeverDispatched

	case paymentv1.SepRetryMode_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW:
		admission.Mode = model.SepRetryUnresolvedAfterWindow

	default:
		return model.SepRetryAdmission{}, fmt.Errorf("%s: unsupported admission mode", op)
	}

	switch raw.GetStatus() {
	case paymentv1.SepRetryAdmissionStatus_SEP_RETRY_ADMISSION_STATUS_RECORDED_UNCONSUMED:
		admission.Status = model.SepRetryRecordedUnconsumed

	case paymentv1.SepRetryAdmissionStatus_SEP_RETRY_ADMISSION_STATUS_CONSUMED:
		admission.Status = model.SepRetryConsumed

	default:
		return model.SepRetryAdmission{}, fmt.Errorf("%s: unsupported admission status", op)
	}

	return admission, nil
}
