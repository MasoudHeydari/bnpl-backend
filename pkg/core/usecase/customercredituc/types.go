package customercredituc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SummaryStatus is a REST-facing credit summary state distinct from persisted limit status.
type SummaryStatus string

const (
	// SummaryStatusActive indicates a current, usable credit limit assignment.
	SummaryStatusActive SummaryStatus = "active"

	// SummaryStatusNotAssigned indicates no credit limit has been assigned yet
	// (credit assessment has not completed). This is not an assessed zero balance.
	SummaryStatusNotAssigned SummaryStatus = "not_assigned"

	// SummaryStatusExpired indicates a historical limit exists but is not currently usable.
	SummaryStatusExpired SummaryStatus = "expired"
)

// Input identifies the authenticated customer via gateway subject + mobile for credit summary.
type Input struct {
	// SubjectID is the Identity Service subject from x-auth-subject-id
	// (customer_profiles.external_subject_id).
	SubjectID model.SubjectID

	// MobileE164 is the gateway-injected authenticated mobile
	// (x-auth-mobile-number ← JWT auth_mobile_number), canonical E.164.
	MobileE164 string

	// CreditKind requests one product only; empty keeps legacy pay-in-four.
	CreditKind model.CreditKind
}

// Output carries the customer's current BNPL credit summary.
type CreditUsage struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type Output struct {
	CreditRequest *model.CreditRequestSummary

	CreditUsage CreditUsage

	// CustomerID is the internal customer_profiles.id primary key.
	CustomerID model.CustomerID

	// CreditKind prevents the UI from combining unrelated credit capacities.
	CreditKind model.CreditKind

	// LimitAmountMinor is the governed total credit capacity in minor units.
	LimitAmountMinor uint64

	// OutstandingAmountMinor is committed financed exposure in minor units.
	// It remains visible while purchases are blocked (for example suspension).
	OutstandingAmountMinor uint64

	// RemainingAmountMinor is limit minus outstanding. It remains visible while
	// purchases are blocked so frontends can show inactive capacity.
	RemainingAmountMinor uint64

	// AvailableAmountMinor is remaining usable credit in minor currency units
	// (limit minus committed financed exposure; zero while new-credit use is blocked).
	// Prefer RemainingAmountMinor + SpendableAmountMinor for new clients.
	AvailableAmountMinor uint64

	// PurchaseAllowed reports whether the customer may start a new purchase
	// with this credit now. It is false while collections restrictions, an
	// unpaid previous cycle, or the credit scope (suspended, pending, or
	// terminating organizational membership) block new credit use.
	PurchaseAllowed bool

	// SpendableAmountMinor is the amount the customer can spend right now. It
	// equals RemainingAmountMinor when PurchaseAllowed is true and is zero
	// whenever PurchaseAllowed is false.
	SpendableAmountMinor uint64

	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency

	// Status is the current lifecycle status.
	Status SummaryStatus

	// LimitStatus is the persisted credit-limit status when a limit exists.
	LimitStatus *model.CreditAccountStatus

	// ExpiresAt is when the offer, session, or limit expires.
	ExpiresAt *time.Time
}
