//go:build development

package fake

import (
	"context"
	"strings"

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
