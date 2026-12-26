package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantFinancingEligibilityID is the internal BNPL primary key for a merchant
// financing eligibility.
type MerchantFinancingEligibilityID uuid.UUID

// ParseMerchantFinancingEligibilityID parses a MerchantFinancingEligibilityID from its canonical string form.
func ParseMerchantFinancingEligibilityID(value string) (MerchantFinancingEligibilityID, error) {
	const op = "model.ParseMerchantFinancingEligibilityID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantFinancingEligibilityID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantFinancingEligibilityID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantFinancingEligibilityID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant financing eligibility id identifier.
func (id MerchantFinancingEligibilityID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant financing eligibility id identifier is unset.
func (id MerchantFinancingEligibilityID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantFinancingEligibilityID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantFinancingEligibilityID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantFinancingEligibilityID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantFinancingEligibilityID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantFinancingEligibilityID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantFinancingEligibilityID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

var (
	// ErrInvalidEligibilityStatus is returned when an eligibility status is
	// unknown.
	ErrInvalidEligibilityStatus = errors.New("invalid eligibility status")

	// ErrInvalidMerchantFinancingEligibility is returned when a merchant
	// financing eligibility violates domain rules.
	ErrInvalidMerchantFinancingEligibility = errors.New("invalid merchant financing eligibility")
)

// EligibilityStatus identifies the state of a merchant's eligibility to offer a
// financing plan or sell through a purchase channel. It is shared by
// MerchantFinancingEligibility and MerchantPurchaseChannelEligibility.
//
// Eligibility is relational BNPL state; it does not duplicate Policy Maker
// decisions and approving it does not by itself activate credit sales.
type EligibilityStatus string

const (
	// RequestedEligibilityStatus indicates the merchant asked for eligibility
	// and a decision is pending.
	RequestedEligibilityStatus EligibilityStatus = "requested"

	// ApprovedEligibilityStatus indicates the eligibility is granted.
	ApprovedEligibilityStatus EligibilityStatus = "approved"

	// SuspendedEligibilityStatus indicates a granted eligibility is
	// temporarily withdrawn.
	SuspendedEligibilityStatus EligibilityStatus = "suspended"

	// RevokedEligibilityStatus indicates a granted eligibility was withdrawn.
	// The merchant may re-request it.
	RevokedEligibilityStatus EligibilityStatus = "revoked"

	// RejectedEligibilityStatus indicates the request was declined. The
	// merchant may re-request it.
	RejectedEligibilityStatus EligibilityStatus = "rejected"
)

// A (merchant, plan/channel) pair has a single row, so re-applying after a
// rejection or revocation moves the same row back to requested. No state is
// terminal.
var eligibilityStatusTransitions = newStatusTransitionTable(
	"eligibility status",
	map[EligibilityStatus][]EligibilityStatus{
		RequestedEligibilityStatus: {
			ApprovedEligibilityStatus,
			RejectedEligibilityStatus,
		},
		ApprovedEligibilityStatus: {
			SuspendedEligibilityStatus,
			RevokedEligibilityStatus,
		},
		SuspendedEligibilityStatus: {
			ApprovedEligibilityStatus,
			RevokedEligibilityStatus,
		},
		RevokedEligibilityStatus: {
			RequestedEligibilityStatus,
		},
		RejectedEligibilityStatus: {
			RequestedEligibilityStatus,
		},
	},
	nil,
)

// IsValid reports whether the status is known by the domain.
func (s EligibilityStatus) IsValid() bool { return eligibilityStatusTransitions.isValid(s) }

// CanTransitionTo reports whether the status may change to next.
func (s EligibilityStatus) CanTransitionTo(next EligibilityStatus) bool {
	return eligibilityStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the status may not change to next.
func (s EligibilityStatus) ValidateTransitionTo(next EligibilityStatus) error {
	return eligibilityStatusTransitions.validateTransitionTo(s, next)
}

// IsApproved reports whether the eligibility currently grants access.
func (s EligibilityStatus) IsApproved() bool { return s == ApprovedEligibilityStatus }

// String returns the wire/database status value.
func (s EligibilityStatus) String() string { return string(s) }

// MerchantFinancingEligibility records whether one merchant may offer one
// Financing Plan.
type MerchantFinancingEligibility struct {
	// ID is the internal BNPL primary key.
	ID MerchantFinancingEligibilityID `db:"id" json:"id"`

	// MerchantProfileID is the merchant the eligibility belongs to.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// FinancingPlanID is the plan the merchant may offer.
	FinancingPlanID FinancingPlanID `db:"financing_plan_id" json:"financing_plan_id"`

	// FinancingPlanVersionID is the exact reviewed, published commercial
	// version. A different version never inherits this approval.
	FinancingPlanVersionID FinancingPlanVersionID `db:"financing_plan_version_id" json:"financing_plan_version_id"`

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
func (e MerchantFinancingEligibility) Validate() error {
	const op = "model.MerchantFinancingEligibility.Validate"

	if e.MerchantProfileID.IsZero() {
		return fmt.Errorf("%s: %w: merchant profile id is required", op, ErrInvalidMerchantFinancingEligibility)
	}

	if e.FinancingPlanID.IsZero() || e.FinancingPlanVersionID.IsZero() {
		return fmt.Errorf("%s: %w: financing plan and exact version ids are required", op, ErrInvalidMerchantFinancingEligibility)
	}

	if !e.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidEligibilityStatus, e.Status)
	}

	if e.Status == RequestedEligibilityStatus && e.DecidedAt != nil {
		return fmt.Errorf("%s: %w: requested eligibility cannot be decided", op, ErrInvalidMerchantFinancingEligibility)
	}

	return nil
}

// IsApproved reports whether the merchant may currently offer the plan.
func (e MerchantFinancingEligibility) IsApproved() bool { return e.Status.IsApproved() }

// AllowsVersion checks exact merchant ownership and published material
// version. It deliberately does not consult the name or public display flags.
// New commitments must additionally gate the current plan, merchant, channel,
// effective Agreement and Checkout policy; historical servicing does not call it.
func (e MerchantFinancingEligibility) AllowsVersion(merchant MerchantProfileID, plan FinancingPlanID, version FinancingPlanVersionID) bool {
	return e.IsApproved() && !merchant.IsZero() && !plan.IsZero() && !version.IsZero() &&
		e.MerchantProfileID == merchant && e.FinancingPlanID == plan && e.FinancingPlanVersionID == version
}
