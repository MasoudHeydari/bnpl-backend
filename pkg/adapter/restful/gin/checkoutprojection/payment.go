package checkoutprojection

import (
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// PaymentSchema is the common customer-facing logical payment representation.
// It never contains Financial Core intent, attempt, session, or ledger IDs.
// Checkout token/OTP authority remains with the checkout resource.
type PaymentSchema struct {
	ID          uuid.UUID      `json:"id" format:"uuid"`
	Status      string         `json:"status" enums:"processing,requires_customer_action,succeeded,released,failed,expired,pending_review"`
	AmountMinor uint64         `json:"amount_minor"`
	Currency    model.Currency `json:"currency"`
	RedirectURL string         `json:"redirect_url,omitempty"`
	ExpiresAt   *time.Time     `json:"expires_at,omitempty"`
	NextAction  string         `json:"next_action" enums:"wait,resume_payment,none,review_retry"`
}

// Payment returns the common REST representation without domain decisions.
func Payment(view *paymentview.View) *PaymentSchema {
	if view == nil {
		return nil
	}
	return &PaymentSchema{ID: view.ID, Status: string(view.Status), AmountMinor: view.AmountMinor, Currency: view.Currency, RedirectURL: view.RedirectURL, ExpiresAt: view.ExpiresAt, NextAction: string(view.NextAction)}
}

// CheckoutPayment projects a confirmed checkout action through the common
// financial view, independently of the checkout/contract lifecycle.
func CheckoutPayment(output checkoutsessionuc.ConfirmOutput) *PaymentSchema {
	view := paymentview.Checkout(output.Contract.ID, output.PaymentAttempt)
	if view == nil {
		return nil
	}
	if output.PaymentRequired {
		var expiration *time.Time
		if expires, err := time.Parse(time.RFC3339Nano, output.Payment.ExpiresAt); err == nil {
			expiration = &expires
		}
		v := view.WithAction(output.Payment.PaymentLink, expiration)
		view = &v
	}
	return Payment(view)
}
