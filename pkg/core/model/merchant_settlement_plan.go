package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantSettlementPlanID uniquely identifies a settlement plan.
type MerchantSettlementPlanID uuid.UUID

// ParseMerchantSettlementPlanID parses a MerchantSettlementPlanID from its canonical string form.
func ParseMerchantSettlementPlanID(value string) (MerchantSettlementPlanID, error) {
	const op = "model.ParseMerchantSettlementPlanID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantSettlementPlanID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantSettlementPlanID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantSettlementPlanID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant settlement plan id identifier.
func (id MerchantSettlementPlanID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant settlement plan id identifier is unset.
func (id MerchantSettlementPlanID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantSettlementPlanID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantSettlementPlanID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantSettlementPlanID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantSettlementPlanID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantSettlementPlanID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantSettlementPlanID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// ErrInvalidMerchantSettlementPlan is returned when plan invariants fail.
var ErrInvalidMerchantSettlementPlan = errors.New("invalid merchant settlement plan")

// MerchantSettlementPlanStatus is the plan lifecycle.
type MerchantSettlementPlanStatus string

// Known merchant settlement plan lifecycle statuses.
const (
	PendingMerchantSettlementPlanStatus   MerchantSettlementPlanStatus = "pending"
	CanceledMerchantSettlementPlanStatus  MerchantSettlementPlanStatus = "canceled"
	CompletedMerchantSettlementPlanStatus MerchantSettlementPlanStatus = "completed"
	AdjustedMerchantSettlementPlanStatus  MerchantSettlementPlanStatus = "adjusted"
)

var merchantSettlementPlanStatusTransitions = newStatusTransitionTable(
	"merchant settlement plan status",
	map[MerchantSettlementPlanStatus][]MerchantSettlementPlanStatus{
		PendingMerchantSettlementPlanStatus: {
			CanceledMerchantSettlementPlanStatus,
			CompletedMerchantSettlementPlanStatus,
			AdjustedMerchantSettlementPlanStatus,
		},
		AdjustedMerchantSettlementPlanStatus: {
			CanceledMerchantSettlementPlanStatus,
			CompletedMerchantSettlementPlanStatus,
			AdjustedMerchantSettlementPlanStatus,
		},
	},
	[]MerchantSettlementPlanStatus{
		CanceledMerchantSettlementPlanStatus,
		CompletedMerchantSettlementPlanStatus,
	},
)

// IsValid reports whether the plan status is known by the domain.
func (s MerchantSettlementPlanStatus) IsValid() bool {
	return merchantSettlementPlanStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the plan status may change to next.
func (s MerchantSettlementPlanStatus) CanTransitionTo(next MerchantSettlementPlanStatus) bool {
	return merchantSettlementPlanStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the plan status may not change to next.
func (s MerchantSettlementPlanStatus) ValidateTransitionTo(next MerchantSettlementPlanStatus) error {
	return merchantSettlementPlanStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the plan status is terminal.
func (s MerchantSettlementPlanStatus) IsTerminal() bool {
	return merchantSettlementPlanStatusTransitions.isTerminal(s)
}

// MerchantSettlementPlan freezes gross/commission/net for one contract and owns
// the settlement installment schedule.
//
// Overpayment after refund (successful payouts exceeding revised net) does not
// get a separate recovery_obligations table. recoverable_amount_minor lives on
// this plan row (with adjustment history in metadata); FC owns clawback.
// Successful installment amounts are never rewritten.
type MerchantSettlementPlan struct {
	// ID uniquely identifies this settlement plan.
	ID MerchantSettlementPlanID `db:"id" json:"id"`

	// ContractID is the activated customer purchase contract (one plan per contract).
	ContractID ContractID `db:"contract_id" json:"contract_id"`

	// MerchantCommissionID references the assessed commission snapshot.
	MerchantCommissionID MerchantCommissionID `db:"merchant_commission_id" json:"merchant_commission_id"`

	// MerchantProfileID identifies the merchant BNPL profile.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// GrossPurchaseAmountMinor is the full purchase amount including upfront cash.
	GrossPurchaseAmountMinor uint64 `db:"gross_purchase_amount_minor" json:"gross_purchase_amount_minor"`

	// CommissionAmountMinor is the BNPL commission deducted from gross.
	CommissionAmountMinor uint64 `db:"commission_amount_minor" json:"commission_amount_minor"`

	// NetSettlementAmountMinor is Gross − Commission (CHECK-enforced in SQL).
	NetSettlementAmountMinor uint64 `db:"net_settlement_amount_minor" json:"net_settlement_amount_minor"`

	// Currency is the monetary currency of the amounts.
	Currency Currency `db:"currency" json:"currency"`

	// PolicyID identifies the merchant_settlement policy used for the schedule.
	PolicyID string `db:"policy_id" json:"policy_id"`

	// PolicyVersion is the immutable policy version used for the schedule.
	PolicyVersion string `db:"policy_version" json:"policy_version"`

	// AgreementID optionally links the commercial agreement that authorized terms.
	AgreementID *AgreementID `db:"agreement_id" json:"agreement_id,omitempty"`

	// Status is the plan lifecycle status.
	Status MerchantSettlementPlanStatus `db:"status" json:"status"`

	// ActivationRecognizedAt is the FC-authoritative contract activation instant.
	ActivationRecognizedAt time.Time `db:"activation_recognized_at" json:"activation_recognized_at"`

	// RecoverableAmountMinor is set when successful payouts exceed revised net
	// after refund; actual clawback is FC-owned (no fourth obligations table).
	RecoverableAmountMinor uint64 `db:"recoverable_amount_minor" json:"recoverable_amount_minor"`

	// Metadata holds adjustment history and non-column facts.
	Metadata json.RawMessage `db:"metadata" json:"metadata"`

	// CreatedAt is when the row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the row was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// NetFromGrossAndCommission returns Gross − Commission.
func NetFromGrossAndCommission(grossMinor, commissionMinor uint64) (uint64, error) {
	return SubtractAmountMinor(grossMinor, commissionMinor)
}

// Validate checks plan invariants including net = gross − commission.
func (p MerchantSettlementPlan) Validate() error {
	const op = "model.MerchantSettlementPlan.Validate"

	if p.ContractID.IsZero() || p.MerchantCommissionID.IsZero() || p.MerchantProfileID.IsZero() {
		return fmt.Errorf("%s: %w: identities required", op, ErrInvalidMerchantSettlementPlan)
	}

	expectedNet, err := NetFromGrossAndCommission(p.GrossPurchaseAmountMinor, p.CommissionAmountMinor)
	if err != nil {
		return fmt.Errorf("%s: %w: %v", op, ErrInvalidMerchantSettlementPlan, err)
	}

	if p.NetSettlementAmountMinor != expectedNet {
		return fmt.Errorf("%s: %w: net must equal gross minus commission", op, ErrInvalidMerchantSettlementPlan)
	}

	if !p.Currency.IsValid() || p.PolicyID == "" || p.PolicyVersion == "" {
		return fmt.Errorf("%s: %w: currency/policy", op, ErrInvalidMerchantSettlementPlan)
	}

	if !p.Status.IsValid() {
		return fmt.Errorf("%s: %w: status", op, ErrInvalidMerchantSettlementPlan)
	}

	if p.ActivationRecognizedAt.IsZero() {
		return fmt.Errorf("%s: %w: activation recognized at required", op, ErrInvalidMerchantSettlementPlan)
	}

	if err := ValidateNonNegativeAmountMinor(p.RecoverableAmountMinor); err != nil {
		return fmt.Errorf("%s: %w: recoverable", op, ErrInvalidMerchantSettlementPlan)
	}

	return nil
}

// AllocateNetByShareBPS splits netMinor across shareBPS with floor division
// for every non-final share; the final share absorbs the remainder so amounts
// sum exactly to net. Floor (not half-up) guarantees the running total never
// exceeds net, so any small net over many shares stays allocatable.
//
// shareBPS must be non-empty, contain no zero share, and sum exactly to
// MaxRateBPS (10000).
func AllocateNetByShareBPS(netMinor uint64, shareBPS []RateBPS) ([]uint64, error) {
	const op = "model.AllocateNetByShareBPS"

	if len(shareBPS) == 0 {
		return nil, fmt.Errorf("%s: %w: at least one share is required", op, ErrInvalidMerchantSettlementPlan)
	}

	for i, share := range shareBPS {
		if share == 0 {
			return nil, fmt.Errorf("%s: %w: share_bps[%d]", op, ErrInvalidMerchantSettlementPlan, i)
		}
	}

	amounts, err := AllocateByShareBPS(netMinor, shareBPS)
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %w", op, ErrInvalidMerchantSettlementPlan, err)
	}

	return amounts, nil
}

// ValidateSettlementInstallmentAmounts checks that installment amounts sum to
// netMinor and share_bps sum to MaxRateBPS.
func ValidateSettlementInstallmentAmounts(
	netMinor uint64,
	installments []MerchantSettlementInstallment,
) error {
	const op = "model.ValidateSettlementInstallmentAmounts"

	if len(installments) == 0 {
		return fmt.Errorf("%s: %w: at least one installment is required", op, ErrInvalidMerchantSettlementPlan)
	}

	var (
		amountSum uint64
		shareSum  RateBPS
	)

	for i := range installments {
		inst := installments[i]
		if err := inst.Validate(); err != nil {
			return fmt.Errorf("%s: installments[%d]: %w", op, i, err)
		}

		if inst.Sequence != i+1 {
			return fmt.Errorf(
				"%s: %w: installments[%d]: expected sequence %d",
				op,
				ErrInvalidMerchantSettlementPlan,
				i,
				i+1,
			)
		}

		var err error
		amountSum, err = AddAmountMinor(amountSum, inst.AmountMinor)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}

		shareSum += RateBPS(inst.ShareBPS)
	}

	if shareSum != MaxRateBPS {
		return fmt.Errorf(
			"%s: %w: share_bps must sum to %d, got %d",
			op,
			ErrInvalidMerchantSettlementPlan,
			MaxRateBPS,
			shareSum,
		)
	}

	if amountSum != netMinor {
		return fmt.Errorf(
			"%s: %w: installment amounts %d must equal net %d",
			op,
			ErrInvalidMerchantSettlementPlan,
			amountSum,
			netMinor,
		)
	}

	return nil
}
