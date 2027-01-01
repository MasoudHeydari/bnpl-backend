package paymentview

import (
	"crypto/sha256"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Status and NextAction have the same financial meaning across payment domains.
// Checkout completion, contract status, and repayment posting remain separate.
type Status string
type NextAction string

const (
	Processing             Status = "processing"
	RequiresCustomerAction Status = "requires_customer_action"
	Succeeded              Status = "succeeded"
	Released               Status = "released"
	Failed                 Status = "failed"
	Expired                Status = "expired"
	PendingReview          Status = "pending_review"

	Wait          NextAction = "wait"
	ResumePayment NextAction = "resume_payment"
	None          NextAction = "none"
	ReviewRetry   NextAction = "review_retry"
)

// View contains only the logical BNPL payment and customer-safe financial facts.
type View struct {
	ID          uuid.UUID
	Status      Status
	AmountMinor uint64
	Currency    model.Currency
	RedirectURL string
	ExpiresAt   *time.Time
	NextAction  NextAction
}

// CheckoutID uses UUIDv8 derived from the stable BNPL contract identity.
// The PostgreSQL generated column uses the same exact expression.
// This ID is never an authorization credential.
func CheckoutID(id model.ContractID) uuid.UUID {
	digest := sha256.Sum256([]byte("bnpl:checkout:payment:v1:" + id.String()))
	var v uuid.UUID
	copy(v[:], digest[:16])
	v[6] = (v[6] & 0x0f) | 0x80
	v[8] = (v[8] & 0x0f) | 0x80
	return v
}

func New(id uuid.UUID, amount uint64, currency model.Currency) View {
	return View{ID: id, AmountMinor: amount, Currency: currency, Status: Processing, NextAction: Wait}
}

// WithAction is only a display projection of a domain-authorized current
// action, never a new authority. Unsafe/absent URLs remain undisclosed.
func (v View) WithAction(raw string, expires *time.Time) View {
	link := SafeRedirectURL(raw)
	if link == "" || v.Status != Processing {
		return v
	}
	v.Status, v.NextAction, v.RedirectURL = RequiresCustomerAction, ResumePayment, link
	v.ExpiresAt = expires
	return v
}

func SafeRedirectURL(raw string) string {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return ""
	}
	return raw
}

// Checkout projects only an existing checkout-first-installment financial
// attempt. A zero-down contract or mismatched debt never acquires a payment.
func Checkout(contractID model.ContractID, attempt model.PaymentAttempt) *View {
	if contractID.IsZero() || attempt.ID.IsZero() || attempt.ContractID != contractID ||
		attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose || attempt.AmountMinor == 0 || !attempt.Currency.IsValid() {
		return nil
	}
	view := New(CheckoutID(contractID), attempt.AmountMinor, attempt.Currency)
	switch {
	case attempt.State == model.SucceededPaymentAttemptState && attempt.FinancialOutcomeResolved:
		view.Status, view.NextAction = Succeeded, None
	case attempt.State == model.ManualReviewRequiredPaymentAttemptState:
		view.Status = PendingReview
	case attempt.FinancialOutcomeResolved && attempt.FinancialPaidAt == nil && attempt.AppliedAt == nil:
		switch attempt.State {
		case model.FailedPaymentAttemptState, model.CanceledPaymentAttemptState:
			view.Status, view.NextAction = Failed, ReviewRetry
		case model.ExpiredPaymentAttemptState:
			view.Status, view.NextAction = Expired, None
		}
	}
	return &view
}

// Collection projects local accounting state, not an optimistic provider status.
func Collection(id uuid.UUID, amount uint64, currency model.Currency, status model.RepaymentBatchStatus, expires *time.Time) View {
	view := New(id, amount, currency)
	view.ExpiresAt = expires
	switch status {
	case model.PostedRepaymentBatchStatus:
		view.Status, view.NextAction = Succeeded, None
	case model.ReleasedRepaymentBatchStatus:
		view.Status, view.NextAction = Released, None
	case model.FailedRepaymentBatchStatus:
		view.Status, view.NextAction = Failed, None
	case model.ExpiredRepaymentBatchStatus:
		view.Status, view.NextAction = Expired, None
	case model.ManualReviewRepaymentBatchStatus:
		view.Status = PendingReview
	}
	return view
}
