package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantPurchaseChannelEligibilityID is the internal BNPL primary key for a merchant
// purchase channel eligibility.
type MerchantPurchaseChannelEligibilityID uuid.UUID

// ParseMerchantPurchaseChannelEligibilityID parses a MerchantPurchaseChannelEligibilityID from its canonical string form.
func ParseMerchantPurchaseChannelEligibilityID(value string) (MerchantPurchaseChannelEligibilityID, error) {
	const op = "model.ParseMerchantPurchaseChannelEligibilityID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantPurchaseChannelEligibilityID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantPurchaseChannelEligibilityID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantPurchaseChannelEligibilityID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant purchase channel eligibility id identifier.
func (id MerchantPurchaseChannelEligibilityID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant purchase channel eligibility id identifier is unset.
func (id MerchantPurchaseChannelEligibilityID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantPurchaseChannelEligibilityID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantPurchaseChannelEligibilityID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantPurchaseChannelEligibilityID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantPurchaseChannelEligibilityID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantPurchaseChannelEligibilityID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantPurchaseChannelEligibilityID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// ErrInvalidMerchantPurchaseChannelEligibility is returned when a merchant
// purchase channel eligibility violates domain rules.
var ErrInvalidMerchantPurchaseChannelEligibility = errors.New("invalid merchant purchase channel eligibility")

// MerchantPurchaseChannelEligibility records whether one merchant may sell
// through one PurchaseChannel (online, pos, payment_link).
type MerchantPurchaseChannelEligibility struct {
	// ID is the internal BNPL primary key.
	ID MerchantPurchaseChannelEligibilityID `db:"id" json:"id"`

	// MerchantProfileID is the merchant the eligibility belongs to.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// Channel is the purchase channel the merchant may sell through.
	Channel PurchaseChannel `db:"channel" json:"channel"`

	// Status is the eligibility state.
	Status EligibilityStatus `db:"status" json:"status"`

	// LastDecisionID is the governed decision that last changed this eligibility.
	LastDecisionID *DecisionID `db:"last_decision_id" json:"last_decision_id,omitempty"`

	// RequestedAt is when the merchant (last) requested the eligibility.
	RequestedAt time.Time `db:"requested_at" json:"requested_at"`

	// DecidedAt is when the status last left requested; nil while undecided.
	DecidedAt *time.Time `db:"decided_at" json:"decided_at,omitempty"`

	// CreatedAt is when the row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the row last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// Validate checks the structural invariants of an eligibility.
func (e MerchantPurchaseChannelEligibility) Validate() error {
	const op = "model.MerchantPurchaseChannelEligibility.Validate"

	if e.MerchantProfileID.IsZero() {
		return fmt.Errorf("%s: %w: merchant profile id is required", op, ErrInvalidMerchantPurchaseChannelEligibility)
	}

	if !e.Channel.IsValid() {
		return fmt.Errorf("%s: %w: unknown purchase channel %q", op, ErrInvalidMerchantPurchaseChannelEligibility, e.Channel)
	}

	if !e.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidEligibilityStatus, e.Status)
	}

	if e.Status == RequestedEligibilityStatus && e.DecidedAt != nil {
		return fmt.Errorf("%s: %w: requested eligibility cannot be decided", op, ErrInvalidMerchantPurchaseChannelEligibility)
	}

	return nil
}

// IsApproved reports whether the merchant may currently sell through the channel.
func (e MerchantPurchaseChannelEligibility) IsApproved() bool { return e.Status.IsApproved() }
