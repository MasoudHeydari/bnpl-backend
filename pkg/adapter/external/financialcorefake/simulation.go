//go:build development

package financialcorefake

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
)

// CheckoutSessionView is the non-sensitive part of a fake payment session.
type CheckoutSessionView struct {
	Status      checkoutpayment.PaymentStatus `json:"status"`
	AmountMinor int64                         `json:"amount_minor"`
	Currency    string                        `json:"currency"`
	ExpiresAt   time.Time                     `json:"expires_at"`
}

// CheckoutSimulationSession resolves the exact fake-generated session, never
// an arbitrary PaymentIntentID or a BNPL-owned identifier.
func (c *Client) CheckoutSimulationSession(sessionID string) (CheckoutSessionView, error) {
	const op = "financialcorefake.Client.CheckoutSimulationSession"

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.checkoutsBySession[sessionID]
	if !ok {
		return CheckoutSessionView{}, notFound(op)
	}

	c.advanceCheckout(entry, c.clock.Now().UTC())

	return CheckoutSessionView{
		Status:      entry.status,
		AmountMinor: entry.result.AmountMinor,
		Currency:    entry.result.Currency,
		ExpiresAt:   entry.result.ExpiresAt,
	}, nil
}

// CompleteCheckoutSimulation applies a terminal outcome to one fake session
// and publishes the official event to the configured bus. The same outcome
// may be replayed after an ambiguous publish; its immutable event identity
// lets the real consumer deduplicate. A conflicting outcome is never applied.
func (c *Client) CompleteCheckoutSimulation(
	ctx context.Context,
	publisher messaging.Publisher,
	topic string,
	sessionID string,
	status checkoutpayment.PaymentStatus,
) error {
	const op = "financialcorefake.Client.CompleteCheckoutSimulation"

	if publisher == nil || strings.TrimSpace(topic) == "" {
		return fmt.Errorf("%s: publisher and topic are required", op)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	intentID, err := c.transitionSimulationSession(sessionID, status)
	if err != nil {
		return fmt.Errorf("%s: resolve simulation outcome: %w", op, err)
	}

	return c.PublishPaymentResult(ctx, publisher, topic, intentID)
}

func (c *Client) transitionSimulationSession(sessionID string, status checkoutpayment.PaymentStatus) (string, error) {
	const op = "financialcorefake.Client.transitionSimulationSession"

	switch status {
	case checkoutpayment.SucceededPaymentStatus, checkoutpayment.FailedPaymentStatus,
		checkoutpayment.CanceledPaymentStatus, checkoutpayment.ExpiredPaymentStatus:

	default:
		return "", invalid(op, "unsupported terminal outcome")
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.checkoutsBySession[sessionID]
	if !ok {
		return "", notFound(op)
	}

	now := c.clock.Now().UTC()
	c.advanceCheckout(entry, now)
	switch entry.status {
	case checkoutpayment.RequiresActionPaymentStatus, checkoutpayment.ProcessingPaymentStatus:
		c.finishCheckout(entry, status, now)

	case status:
		// Exact outcome replay never changes authoritative amounts or times.

	default:
		return "", precondition(op, "terminal payment cannot transition to a different outcome")
	}

	return entry.result.PaymentIntentID, nil
}
