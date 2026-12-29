//go:build development

package fake

import (
	"time"

	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RecordCheckoutSEPAccounting simulates committed FC accounting independently
// of historical intent/attempt status. It is a Development fixture control,
// not a published API or an authorization to manufacture bank evidence.
func (c *Client) RecordCheckoutSEPAccounting(intentID, attemptID string) (extcheckoutpayment.ReceiptFirstAccounting, error) {
	const op = "financialcorefake.Client.RecordCheckoutSEPAccounting"
	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.checkoutsByIntent[intentID]
	if entry == nil || entry.result.PaymentAttemptID != attemptID || entry.wire.GetProviderCode() != "sep" {
		return extcheckoutpayment.ReceiptFirstAccounting{}, notFound(op)
	}
	if entry.sepEvidence == nil || !entry.sepEvidence.PositiveRecorded {
		return extcheckoutpayment.ReceiptFirstAccounting{}, precondition(op, "authoritative positive provider evidence required before accounting")
	}
	if entry.receivable != nil {
		return extcheckoutpayment.ReceiptFirstAccounting{}, precondition(op, "checkout SEP accounting requires purchase debt")
	}

	return *c.recordCheckoutPrimaryAccounting(entry, c.clock.Now().UTC()), nil
}

// checkoutPrimaryAccounting is scoped to the stable business source and the
// exact collection obligation shared by the admitted predecessor/successor.
func (c *Client) checkoutPrimaryAccounting(target *checkout) *extcheckoutpayment.ReceiptFirstAccounting {
	for _, entry := range c.checkoutsByIntent {
		if entry.source == target.source && entry.obligationID == target.obligationID && entry.accountingReceipt != nil {
			return entry.accountingReceipt
		}
	}
	return nil
}

func (c *Client) recordCheckoutPrimaryAccounting(entry *checkout, at time.Time) *extcheckoutpayment.ReceiptFirstAccounting {
	if proof := c.checkoutPrimaryAccounting(entry); proof != nil {
		// Later positive bank evidence is not a second allocation of this debt.
		// Excess collection/restoration belongs to FC, never BNPL economics.
		return proof
	}
	proof := &extcheckoutpayment.ReceiptFirstAccounting{
		ReceiptID:               externalID(),
		AppliedPaymentIntentID:  entry.result.PaymentIntentID,
		AppliedPaymentAttemptID: entry.result.PaymentAttemptID,
		AmountMinor:             entry.result.AmountMinor,
		Currency:                model.Currency(entry.result.Currency),
		AccountedAt:             at.UTC(),
	}
	entry.accountingReceipt = proof
	return proof
}

func (c *Client) checkoutCashLegAccounted(entry *checkout) bool {
	if proof := c.checkoutPrimaryAccounting(entry); proof != nil {
		return proof.AppliedPaymentIntentID == entry.result.PaymentIntentID
	}
	return entry.status == extcheckoutpayment.SucceededPaymentStatus
}
