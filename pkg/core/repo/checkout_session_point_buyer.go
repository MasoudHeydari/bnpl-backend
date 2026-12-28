package repo

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PublishedPointBuyerSessionQuery looks up only a buyer's published Point row.
// SessionID is available only to the caller that just prepared the checkout;
// all public continuation calls must use SessionToken instead.
type PublishedPointBuyerSessionQuery struct {
	SessionToken model.CheckoutSessionToken
	SessionID    model.CheckoutSessionID
	Subject      model.ExternalSubjectID
	LinkToken    string
	At           time.Time
}

// PublishedPointBuyerSession exposes the stored inputs for a continuation.
// Availability is observational only; the transaction must still recheck it.
type PublishedPointBuyerSession struct {
	Session               model.CheckoutSession
	Source                model.PointCheckoutSource
	ActivationRevision    int64
	PlanKind              model.CreditKind
	Plan                  model.FinancingPlanPresentation
	SourceUsable          bool
	RetryPaymentAvailable bool
	FinancialClaim        bool
	ContractStatus        model.ContractStatus
	// PaymentActionAttemptID is the currently payable attempt in the same SQL snapshot as Session.
	PaymentActionAttemptID  *model.PaymentAttemptID
	CurrentPaymentAttemptID *model.PaymentAttemptID
}
