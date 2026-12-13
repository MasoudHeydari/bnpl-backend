//go:build development

package financialcorefake

import (
	"context"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
)

// CreateInstallmentPayment creates a replayable session without claiming
// repayment. The existing payment-event or collection lanes remain authoritative.
func (c *Client) CreateInstallmentPayment(
	ctx context.Context,
	input installmentpayment.CreateInstallmentPaymentInput,
) (installmentpayment.CreateInstallmentPaymentResult, error) {
	const op = "financialcorefake.Client.CreateInstallmentPayment"

	if err := dependencyFailure(ctx, c.config.CheckoutOutcome); err != nil {
		return installmentpayment.CreateInstallmentPaymentResult{}, err
	}

	if strings.TrimSpace(input.IdempotencyKey) == "" || input.TenantID == "" || input.ContextID == "" ||
		input.ContractID.IsZero() || input.InstallmentID.IsZero() || input.CustomerID.IsZero() ||
		input.AmountMinor <= 0 || input.Currency == "" || !input.Channel.IsValid() {
		return installmentpayment.CreateInstallmentPaymentResult{}, invalid(op, "incomplete installment payment")
	}

	if input.Payer != nil {
		if err := installmentpayment.ValidateFinancialCoreRepaymentPayer(*input.Payer); err != nil {
			return installmentpayment.CreateInstallmentPaymentResult{}, err
		}

		if input.Payer.CustomerID == nil || *input.Payer.CustomerID != input.CustomerID {
			return installmentpayment.CreateInstallmentPaymentResult{}, precondition(op, "installment payer must match debtor")
		}
	}

	facts := input
	// Local receipts and caller audit fingerprints do not change the business command.
	facts.IdempotencyRecordID = ""
	facts.RequestFingerprint = ""
	digest, err := fingerprint(facts)
	if err != nil {
		return installmentpayment.CreateInstallmentPaymentResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.installments[input.IdempotencyKey]; ok {
		if existing.digest != digest {
			return installmentpayment.CreateInstallmentPaymentResult{}, conflict(op)
		}

		result := copyInstallment(existing.result)
		result.ReusedIdempotentResult = true

		return result, nil
	}

	sessionID := externalID()
	link := c.paymentURL(sessionID)
	expires := c.clock.Now().UTC().Add(c.config.InstallmentTTL)
	result := installmentpayment.CreateInstallmentPaymentResult{
		FinancialPaymentIntentID:  externalID(),
		FinancialPaymentSessionID: sessionID,
		PaymentURL:                &link,
		ExpiresAt:                 &expires,
	}
	c.installments[input.IdempotencyKey] = receipt[installmentpayment.CreateInstallmentPaymentResult]{digest, result}

	if c.config.CheckoutOutcome == lostResponse {
		return installmentpayment.CreateInstallmentPaymentResult{}, lostResponseFailure()
	}

	return copyInstallment(result), nil
}

func copyInstallment(result installmentpayment.CreateInstallmentPaymentResult) installmentpayment.CreateInstallmentPaymentResult {
	link := *result.PaymentURL
	expires := *result.ExpiresAt
	result.PaymentURL = &link
	result.ExpiresAt = &expires

	return result
}

// RequestCancellation returns a synchronous authoritative acknowledgement only
// when cancellation success is explicitly simulated.
func (c *Client) RequestCancellation(
	ctx context.Context,
	input contractcancellation.RequestCancellationInput,
) (contractcancellation.RequestCancellationResult, error) {
	const op = "financialcorefake.Client.RequestCancellation"

	if err := dependencyFailure(ctx, c.config.CancellationOutcome); err != nil {
		if c.config.CancellationOutcome == unavailable {
			return contractcancellation.RequestCancellationResult{}, contractcancellation.Retryable(err)
		}

		return contractcancellation.RequestCancellationResult{}, contractcancellation.Ambiguous(err)
	}

	if strings.TrimSpace(input.IdempotencyKey) == "" || input.TenantID == "" || input.ContextID == "" ||
		input.ContractID.IsZero() || input.CustomerID.IsZero() || !input.Reason.IsValid() {
		return contractcancellation.RequestCancellationResult{}, contractcancellation.Permanent(invalid(op, "incomplete cancellation"))
	}

	digest, err := fingerprint(input)
	if err != nil {
		return contractcancellation.RequestCancellationResult{}, contractcancellation.Permanent(err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.cancellations[input.IdempotencyKey]; ok {
		if existing.digest != digest {
			return contractcancellation.RequestCancellationResult{}, contractcancellation.Permanent(conflict(op))
		}

		result := existing.result
		result.ReusedIdempotentResult = true

		return result, nil
	}

	result := contractcancellation.RequestCancellationResult{
		Accepted: c.config.CancellationOutcome == "accepted" || c.config.CancellationOutcome == lostResponse,
	}
	c.cancellations[input.IdempotencyKey] = receipt[contractcancellation.RequestCancellationResult]{digest, result}

	if c.config.CancellationOutcome == lostResponse {
		return contractcancellation.RequestCancellationResult{}, contractcancellation.Ambiguous(lostResponseFailure())
	}

	return result, nil
}
