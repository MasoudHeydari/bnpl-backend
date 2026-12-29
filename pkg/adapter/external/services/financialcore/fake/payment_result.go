//go:build development

package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentresult"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PublishPaymentResult publishes one existing terminal result to a configured
// development bus. Re-publishing the same terminal result keeps its identity.
// The HTTP controller only calls this through its session-bound operation.
func (c *Client) PublishPaymentResult(
	ctx context.Context,
	publisher messaging.Publisher,
	topic string,
	intentID string,
) error {
	const op = "financialcorefake.Client.PublishPaymentResult"

	if publisher == nil || strings.TrimSpace(topic) == "" {
		return fmt.Errorf("%s: publisher and topic are required", op)
	}

	value, err := c.paymentResult(intentID)
	if err != nil {
		return fmt.Errorf("%s: build payment result: %w", op, err)
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%s: encode payment result: %w", op, err)
	}

	err = publisher.Publish(ctx, topic, messaging.Message{
		Key:       []byte(value.SourceID),
		Value:     payload,
		Topic:     topic,
		Timestamp: value.OccurredAt,
	})
	if err != nil {
		return fmt.Errorf("%s: publish message: %w", op, err)
	}

	return nil
}

func (c *Client) paymentResult(intentID string) (paymentresult.FinancialCorePaymentResultMessage, error) {
	const op = "financialcorefake.Client.paymentResult"

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.checkoutsByIntent[intentID]
	if !ok {
		return paymentresult.FinancialCorePaymentResultMessage{}, notFound(op)
	}

	c.advanceCheckout(entry, c.clock.Now().UTC())
	msg := paymentresult.FinancialCorePaymentResultMessage{
		EventID:          "fake-payment-result-" + entry.result.PaymentIntentID,
		EventType:        "financial_core.payment_result.v1",
		EventVersion:     "1",
		OccurredAt:       entry.completedAt,
		SourceService:    "financial-core",
		SourceType:       entry.source.typ,
		SourceID:         entry.source.id,
		InvoiceID:        entry.result.InvoiceID,
		PaymentIntentID:  entry.result.PaymentIntentID,
		PaymentAttemptID: entry.result.PaymentAttemptID,
		PaymentSessionID: entry.result.PaymentSessionID,
		Currency:         entry.result.Currency,
	}
	switch entry.source.typ {
	case paymentresult.SourceTypeBNPLContract:
		msg.PaymentPurpose = model.CheckoutFirstInstallmentFinancialCorePaymentPurpose

	case "bnpl_payment_attempt":
		msg.PaymentPurpose = model.InstallmentRepaymentFinancialCorePaymentPurpose

	default:
		return paymentresult.FinancialCorePaymentResultMessage{}, precondition(op, "unsupported payment result source")
	}

	if proof := c.checkoutPrimaryAccounting(entry); proof != nil && entry.status == checkoutpayment.ProcessingPaymentStatus {
		// Receipt availability may wake the consumer through either intent;
		// the notification does not mark this selected intent successful.
		msg.OccurredAt = proof.AccountedAt
		msg.Status = paymentresult.SucceededStatus
		msg.PaidAmountMinor = uint64(proof.AmountMinor)
		msg.PaidAt = proof.AccountedAt
		return msg, nil
	}

	switch entry.status {
	case checkoutpayment.SucceededPaymentStatus:
		amount := entry.result.AmountMinor
		if amount <= 0 {
			return paymentresult.FinancialCorePaymentResultMessage{}, precondition(op, "successful payment amount is invalid")
		}

		msg.Status = paymentresult.SucceededStatus
		msg.PaidAmountMinor = uint64(amount)
		msg.PaidAt = entry.completedAt

	case checkoutpayment.FailedPaymentStatus, checkoutpayment.ExpiredPaymentStatus:
		msg.Status = paymentresult.FailedStatus
		code := string(entry.status)
		msg.FailureCode = &code

	case checkoutpayment.CanceledPaymentStatus:
		msg.Status = string(checkoutpayment.CanceledPaymentStatus)

	default:
		return paymentresult.FinancialCorePaymentResultMessage{}, precondition(op, "nonterminal payment has no result event")
	}

	return msg, nil
}
