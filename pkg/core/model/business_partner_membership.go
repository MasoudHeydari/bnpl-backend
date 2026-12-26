package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// BusinessPartnerMembershipID uniquely identifies a business partner membership.
type BusinessPartnerMembershipID uuid.UUID

// ParseBusinessPartnerMembershipID parses a BusinessPartnerMembershipID from its canonical string form.
func ParseBusinessPartnerMembershipID(value string) (BusinessPartnerMembershipID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return BusinessPartnerMembershipID{}, fmt.Errorf("parse business partner membership id: %w", err)
	}

	return BusinessPartnerMembershipID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id BusinessPartnerMembershipID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical membership identifier.
func (id BusinessPartnerMembershipID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this membership identifier is unset.
func (id BusinessPartnerMembershipID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id BusinessPartnerMembershipID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *BusinessPartnerMembershipID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = BusinessPartnerMembershipID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *BusinessPartnerMembershipID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = BusinessPartnerMembershipID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id BusinessPartnerMembershipID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// ErrInvalidBusinessPartnerMembershipStatus is returned when a membership status is unknown.
var ErrInvalidBusinessPartnerMembershipStatus = errors.New("invalid business partner membership status")

// BusinessPartnerMembershipStatus identifies the lifecycle state of a credit
// owner's membership in a business partner organization.
type BusinessPartnerMembershipStatus string

const (
	// PendingBusinessPartnerMembershipStatus indicates the membership was
	// requested and awaits acceptance.
	PendingBusinessPartnerMembershipStatus BusinessPartnerMembershipStatus = "pending"

	// ActiveBusinessPartnerMembershipStatus indicates organizational credit
	// purchases are allowed.
	ActiveBusinessPartnerMembershipStatus BusinessPartnerMembershipStatus = "active"

	// SuspendedBusinessPartnerMembershipStatus indicates purchases are blocked
	// but the membership is still open.
	SuspendedBusinessPartnerMembershipStatus BusinessPartnerMembershipStatus = "suspended"

	// PendingTerminationBusinessPartnerMembershipStatus indicates termination
	// was requested and is draining; purchases are blocked.
	PendingTerminationBusinessPartnerMembershipStatus BusinessPartnerMembershipStatus = "pending_termination"

	// TerminatedBusinessPartnerMembershipStatus indicates the membership is
	// closed and no longer blocks other memberships or scope transfers.
	TerminatedBusinessPartnerMembershipStatus BusinessPartnerMembershipStatus = "terminated"
)

// IsValid reports whether the status is known by the domain.
func (s BusinessPartnerMembershipStatus) IsValid() bool {
	switch s {
	case PendingBusinessPartnerMembershipStatus,
		ActiveBusinessPartnerMembershipStatus,
		SuspendedBusinessPartnerMembershipStatus,
		PendingTerminationBusinessPartnerMembershipStatus,
		TerminatedBusinessPartnerMembershipStatus:
		return true

	default:
		return false
	}
}

// IsOpen reports whether the status is pending, active, suspended, or
// pending_termination.
//
// An open membership blocks membership in any other organization and blocks
// credit scope transfer. Only terminated memberships are closed.
func (s BusinessPartnerMembershipStatus) IsOpen() bool {
	switch s {
	case PendingBusinessPartnerMembershipStatus,
		ActiveBusinessPartnerMembershipStatus,
		SuspendedBusinessPartnerMembershipStatus,
		PendingTerminationBusinessPartnerMembershipStatus:
		return true

	default:
		return false
	}
}

// String returns the wire/database status value.
func (s BusinessPartnerMembershipStatus) String() string { return string(s) }

// CanTransitionTo reports whether the lifecycle permits moving from s to next.
//
// pending -> active | terminated
// active -> suspended | pending_termination | terminated
// suspended -> active | pending_termination | terminated
// pending_termination -> active | suspended | terminated
//
// terminated is final. Moving to terminated additionally requires the owner
// to have no open obligations; that is a use-case invariant, not a pure
// state-machine rule.
func (s BusinessPartnerMembershipStatus) CanTransitionTo(next BusinessPartnerMembershipStatus) bool {
	switch s {
	case PendingBusinessPartnerMembershipStatus:
		return next == ActiveBusinessPartnerMembershipStatus ||
			next == TerminatedBusinessPartnerMembershipStatus

	case ActiveBusinessPartnerMembershipStatus:
		return next == SuspendedBusinessPartnerMembershipStatus ||
			next == PendingTerminationBusinessPartnerMembershipStatus ||
			next == TerminatedBusinessPartnerMembershipStatus

	case SuspendedBusinessPartnerMembershipStatus:
		return next == ActiveBusinessPartnerMembershipStatus ||
			next == PendingTerminationBusinessPartnerMembershipStatus ||
			next == TerminatedBusinessPartnerMembershipStatus

	case PendingTerminationBusinessPartnerMembershipStatus:
		return next == ActiveBusinessPartnerMembershipStatus ||
			next == SuspendedBusinessPartnerMembershipStatus ||
			next == TerminatedBusinessPartnerMembershipStatus

	default:
		return false
	}
}

// BusinessPartnerMembership links one credit owner to one business partner for
// organizational credit.
//
// At most one open membership may exist per credit owner.
type BusinessPartnerMembership struct {
	// ID is the internal BNPL primary key.
	ID BusinessPartnerMembershipID `db:"id" json:"id"`

	// BusinessPartnerID is the sponsoring business partner.
	BusinessPartnerID BusinessPartnerID `db:"business_partner_id" json:"business_partner_id"`

	// CreditOwnerID is the legal person holding the membership.
	CreditOwnerID CreditOwnerID `db:"credit_owner_id" json:"credit_owner_id"`

	// EligibilityDecisionID permanently identifies the one-time approval consumed
	// by this membership (including its closed history).
	EligibilityDecisionID DecisionID `db:"eligibility_decision_id" json:"eligibility_decision_id"`

	// Status is the membership lifecycle state.
	Status BusinessPartnerMembershipStatus `db:"status" json:"status"`

	// CreatedAt is when the membership was requested.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the membership last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`

	// SuspendedAt is when the membership was last suspended, when applicable.
	SuspendedAt *time.Time `db:"suspended_at" json:"suspended_at,omitempty"`

	// TerminationRequestedAt is when termination was requested, when applicable.
	TerminationRequestedAt *time.Time `db:"termination_requested_at" json:"termination_requested_at,omitempty"`

	// TerminationPriorStatus is written by the server, not an API command.
	TerminationPriorStatus *BusinessPartnerMembershipStatus `db:"termination_prior_status" json:"termination_prior_status,omitempty"`

	// TerminatedAt is when the membership was terminated, when applicable.
	TerminatedAt *time.Time `db:"terminated_at" json:"terminated_at,omitempty"`

	// LastDecisionID references the decision that produced the current status.
	LastDecisionID *DecisionID `db:"last_decision_id" json:"last_decision_id,omitempty"`
}

// IsOpen reports whether this membership blocks other organization
// memberships and credit scope transfer.
func (m BusinessPartnerMembership) IsOpen() bool { return m.Status.IsOpen() }

// PurchaseAllowed reports whether organizational credit purchases are allowed.
// Only an active membership allows purchases.
func (m BusinessPartnerMembership) PurchaseAllowed() bool {
	return m.Status == ActiveBusinessPartnerMembershipStatus
}

// BusinessPartnerMembershipEligibility binds an immutable Decision to the
// exact partner and owner, and exposes the membership consuming that approval.
type BusinessPartnerMembershipEligibility struct {
	DecisionID        DecisionID                   `db:"decision_id"`
	BusinessPartnerID BusinessPartnerID            `db:"business_partner_id"`
	CreditOwnerID     CreditOwnerID                `db:"credit_owner_id"`
	ConsumedBy        *BusinessPartnerMembershipID `db:"consumed_by"`
}
