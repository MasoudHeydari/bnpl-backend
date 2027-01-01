package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantCommissionID uniquely identifies an assessed merchant commission.
type MerchantCommissionID uuid.UUID

// ParseMerchantCommissionID parses a MerchantCommissionID from its canonical string form.
func ParseMerchantCommissionID(value string) (MerchantCommissionID, error) {
	const op = "model.ParseMerchantCommissionID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantCommissionID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantCommissionID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantCommissionID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant commission id identifier.
func (id MerchantCommissionID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant commission id identifier is unset.
func (id MerchantCommissionID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantCommissionID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantCommissionID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantCommissionID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantCommissionID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantCommissionID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantCommissionID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ErrInvalidMerchantCommission is returned when commission invariants fail.
var ErrInvalidMerchantCommission = errors.New("invalid merchant commission")

// MerchantCommissionStatus is the lifecycle of an assessed commission snapshot.
type MerchantCommissionStatus string

// Known merchant commission lifecycle statuses.
const (
	AssessedMerchantCommissionStatus MerchantCommissionStatus = "assessed"
	CanceledMerchantCommissionStatus MerchantCommissionStatus = "canceled"
	AdjustedMerchantCommissionStatus MerchantCommissionStatus = "adjusted"
)

var merchantCommissionStatusTransitions = newStatusTransitionTable(
	"merchant commission status",
	map[MerchantCommissionStatus][]MerchantCommissionStatus{
		AssessedMerchantCommissionStatus: {
			CanceledMerchantCommissionStatus,
			AdjustedMerchantCommissionStatus,
		},
		AdjustedMerchantCommissionStatus: {
			CanceledMerchantCommissionStatus,
			AdjustedMerchantCommissionStatus,
		},
	},
	[]MerchantCommissionStatus{
		CanceledMerchantCommissionStatus,
	},
)

// IsValid reports whether the commission status is known by the domain.
func (s MerchantCommissionStatus) IsValid() bool {
	return merchantCommissionStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the commission status may change to next.
func (s MerchantCommissionStatus) CanTransitionTo(next MerchantCommissionStatus) bool {
	return merchantCommissionStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the commission status may not change to next.
func (s MerchantCommissionStatus) ValidateTransitionTo(next MerchantCommissionStatus) error {
	return merchantCommissionStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the commission status is terminal.
func (s MerchantCommissionStatus) IsTerminal() bool {
	return merchantCommissionStatusTransitions.isTerminal(s)
}

// MerchantCommission is the commercial snapshot of BNPL commission on one
// activated contract. Rows are retained for history: cancel and adjust change
// status (and optionally metadata) rather than deleting the assessment.
type MerchantCommission struct {
	// ID uniquely identifies this commission row.
	ID MerchantCommissionID `db:"id" json:"id"`

	// ContractID is the activated customer purchase contract.
	ContractID ContractID `db:"contract_id" json:"contract_id"`

	// MerchantProfileID identifies the merchant BNPL profile.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// PurchaseChannel is the channel that drove the commission rate selection.
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel"`

	// FinancingPlanCode is optional plan identity when assessment was plan-scoped.
	FinancingPlanCode string `db:"financing_plan_code" json:"financing_plan_code,omitempty"`

	// GrossPurchaseAmountMinor is the full purchase amount including upfront cash.
	GrossPurchaseAmountMinor uint64 `db:"gross_purchase_amount_minor" json:"gross_purchase_amount_minor"`

	// CommissionRateBPS is the assessed rate in basis points (0..10000).
	CommissionRateBPS int `db:"commission_rate_bps" json:"commission_rate_bps"`

	// CommissionAmountMinor is ApplyBPS(gross, rate) at assessment time.
	CommissionAmountMinor uint64 `db:"commission_amount_minor" json:"commission_amount_minor"`

	// Currency is the monetary currency of the amounts.
	Currency Currency `db:"currency" json:"currency"`

	// PolicyID identifies the merchant_commission policy used at assessment.
	PolicyID string `db:"policy_id" json:"policy_id"`

	// PolicyVersion is the immutable policy version used at assessment.
	PolicyVersion string `db:"policy_version" json:"policy_version"`

	// AgreementID optionally links the commercial agreement that authorized rates.
	AgreementID *AgreementID `db:"agreement_id" json:"agreement_id,omitempty"`

	// Status is the commission lifecycle status.
	Status MerchantCommissionStatus `db:"status" json:"status"`

	// ActivationRecognizedAt is the FC-authoritative contract activation instant.
	ActivationRecognizedAt time.Time `db:"activation_recognized_at" json:"activation_recognized_at"`

	// Metadata holds optional adjustment history and non-column facts.
	Metadata json.RawMessage `db:"metadata" json:"metadata"`

	// CreatedAt is when the row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the row was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// NetSettlementAmountMinor returns Gross − Commission for settlement planning.
func (c MerchantCommission) NetSettlementAmountMinor() (uint64, error) {
	return SubtractAmountMinor(c.GrossPurchaseAmountMinor, c.CommissionAmountMinor)
}

// Validate checks commission snapshot invariants.
func (c MerchantCommission) Validate() error {
	const op = "model.MerchantCommission.Validate"

	if c.ContractID.IsZero() || c.MerchantProfileID.IsZero() {
		return fmt.Errorf("%s: %w: contract and merchant are required", op, ErrInvalidMerchantCommission)
	}

	if !c.PurchaseChannel.IsValid() {
		return fmt.Errorf("%s: %w: purchase channel", op, ErrInvalidMerchantCommission)
	}

	if err := ValidatePositiveAmountMinor(c.GrossPurchaseAmountMinor); err != nil {
		return fmt.Errorf("%s: %w: gross: %v", op, ErrInvalidMerchantCommission, err)
	}

	if err := RateBPS(c.CommissionRateBPS).Validate(); err != nil {
		return fmt.Errorf("%s: %w: %v", op, ErrInvalidMerchantCommission, err)
	}

	if err := ValidateNonNegativeAmountMinor(c.CommissionAmountMinor); err != nil {
		return fmt.Errorf("%s: %w: commission amount", op, ErrInvalidMerchantCommission)
	}

	if c.CommissionAmountMinor > c.GrossPurchaseAmountMinor {
		return fmt.Errorf("%s: %w: commission exceeds gross", op, ErrInvalidMerchantCommission)
	}

	if !c.Currency.IsValid() {
		return fmt.Errorf("%s: %w: currency", op, ErrInvalidMerchantCommission)
	}

	if c.PolicyID == "" || c.PolicyVersion == "" {
		return fmt.Errorf("%s: %w: policy identity required", op, ErrInvalidMerchantCommission)
	}

	if !c.Status.IsValid() {
		return fmt.Errorf("%s: %w: status", op, ErrInvalidMerchantCommission)
	}

	if c.ActivationRecognizedAt.IsZero() {
		return fmt.Errorf("%s: %w: activation recognized at required", op, ErrInvalidMerchantCommission)
	}

	return nil
}
