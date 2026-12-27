package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantSettlementInstallmentID uniquely identifies a settlement installment.
type MerchantSettlementInstallmentID uuid.UUID

// ParseMerchantSettlementInstallmentID parses a MerchantSettlementInstallmentID
// from its canonical string form.
func ParseMerchantSettlementInstallmentID(value string) (MerchantSettlementInstallmentID, error) {
	const op = "model.ParseMerchantSettlementInstallmentID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantSettlementInstallmentID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantSettlementInstallmentID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id MerchantSettlementInstallmentID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical merchant settlement installment id identifier.
func (id MerchantSettlementInstallmentID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this merchant settlement installment id is unset.
func (id MerchantSettlementInstallmentID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantSettlementInstallmentID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *MerchantSettlementInstallmentID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantSettlementInstallmentID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *MerchantSettlementInstallmentID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantSettlementInstallmentID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id MerchantSettlementInstallmentID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// ErrInvalidMerchantSettlementInstallment is returned when installment invariants fail.
var ErrInvalidMerchantSettlementInstallment = errors.New("invalid merchant settlement installment")

// MerchantSettlementInstallmentStatus is the payout lifecycle for one share.
type MerchantSettlementInstallmentStatus string

// Known merchant settlement installment lifecycle statuses.
const (
	PendingMerchantSettlementInstallmentStatus   MerchantSettlementInstallmentStatus = "pending"
	ClaimedMerchantSettlementInstallmentStatus   MerchantSettlementInstallmentStatus = "claimed"
	SentMerchantSettlementInstallmentStatus      MerchantSettlementInstallmentStatus = "sent"
	SucceededMerchantSettlementInstallmentStatus MerchantSettlementInstallmentStatus = "succeeded"
	FailedMerchantSettlementInstallmentStatus    MerchantSettlementInstallmentStatus = "failed"
	CanceledMerchantSettlementInstallmentStatus  MerchantSettlementInstallmentStatus = "canceled"
	AdjustedMerchantSettlementInstallmentStatus  MerchantSettlementInstallmentStatus = "adjusted"
)

var merchantSettlementInstallmentStatusTransitions = newStatusTransitionTable(
	"merchant settlement installment status",
	map[MerchantSettlementInstallmentStatus][]MerchantSettlementInstallmentStatus{
		PendingMerchantSettlementInstallmentStatus: {
			ClaimedMerchantSettlementInstallmentStatus,
			CanceledMerchantSettlementInstallmentStatus,
			AdjustedMerchantSettlementInstallmentStatus,
		},
		ClaimedMerchantSettlementInstallmentStatus: {
			SentMerchantSettlementInstallmentStatus,
			PendingMerchantSettlementInstallmentStatus,
			CanceledMerchantSettlementInstallmentStatus,
			AdjustedMerchantSettlementInstallmentStatus,
		},
		SentMerchantSettlementInstallmentStatus: {
			SucceededMerchantSettlementInstallmentStatus,
			FailedMerchantSettlementInstallmentStatus,
		},
		AdjustedMerchantSettlementInstallmentStatus: {
			CanceledMerchantSettlementInstallmentStatus,
			AdjustedMerchantSettlementInstallmentStatus,
		},
	},
	[]MerchantSettlementInstallmentStatus{
		FailedMerchantSettlementInstallmentStatus,
		SucceededMerchantSettlementInstallmentStatus,
		CanceledMerchantSettlementInstallmentStatus,
	},
)

// IsValid reports whether the installment status is known by the domain.
func (s MerchantSettlementInstallmentStatus) IsValid() bool {
	return merchantSettlementInstallmentStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the installment status may change to next.
func (s MerchantSettlementInstallmentStatus) CanTransitionTo(next MerchantSettlementInstallmentStatus) bool {
	return merchantSettlementInstallmentStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the installment status may not change to next.
func (s MerchantSettlementInstallmentStatus) ValidateTransitionTo(
	next MerchantSettlementInstallmentStatus,
) error {
	return merchantSettlementInstallmentStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether this historical payout attempt can no longer
// execute. A terminal failure does not imply the plan has been paid.
func (s MerchantSettlementInstallmentStatus) IsTerminal() bool {
	return merchantSettlementInstallmentStatusTransitions.isTerminal(s)
}

// MerchantSettlementInstallment is one scheduled net payout share.
//
// ClaimOwner/ClaimUntil implement a multi-replica processing lease. Successful
// installment amounts are never rewritten after succeeded; refund adjustments
// use status=adjusted and metadata (including recoverable facts on the plan).
type MerchantSettlementInstallment struct {
	// ID uniquely identifies this settlement installment.
	ID MerchantSettlementInstallmentID `db:"id" json:"id"`

	// PlanID references the owning settlement plan.
	PlanID MerchantSettlementPlanID `db:"plan_id" json:"plan_id"`

	// Sequence is the 1-based order within the plan (unique with plan_id).
	Sequence int `db:"sequence" json:"sequence"`

	// ShareBPS is this installment's share of net in basis points.
	ShareBPS int `db:"share_bps" json:"share_bps"`

	// AmountMinor is the net payout amount for this share.
	AmountMinor uint64 `db:"amount_minor" json:"amount_minor"`

	// DueAt is the Asia/Tehran calendar-computed due instant stored as UTC.
	DueAt time.Time `db:"due_at" json:"due_at"`

	// Status is the payout lifecycle status.
	Status MerchantSettlementInstallmentStatus `db:"status" json:"status"`

	// ClaimOwner is the worker that currently holds the processing lease.
	ClaimOwner *string `db:"claim_owner" json:"claim_owner,omitempty"`

	// ClaimGeneration distinguishes successive leases, even for the same worker.
	ClaimGeneration int64 `db:"claim_generation" json:"-"`

	// ClaimOriginStatus is the exact editable lifecycle state before this lease.
	ClaimOriginStatus *MerchantSettlementInstallmentStatus `db:"claim_origin_status" json:"-"`

	// PreDispatchAttemptCount records transient technical failures before a payout send.
	// NextDispatchAt controls retry eligibility independently of the commercial due date and lease.
	PreDispatchAttemptCount int64      `db:"pre_dispatch_attempt_count" json:"-"`
	NextDispatchAt          *time.Time `db:"next_dispatch_at" json:"-"`

	// LastReconciledAt and NextReconcileAt track technical status polling.
	LastReconciledAt      *time.Time `db:"last_reconciled_at" json:"-"`
	NextReconcileAt       *time.Time `db:"next_reconcile_at" json:"-"`
	ReconcileAttemptCount int        `db:"reconcile_attempt_count" json:"-"`

	// Dispatch identities are frozen before handing an instruction to Financial Core.
	DispatchMerchantID    *string    `db:"dispatch_merchant_id" json:"-"`
	DispatchEntitlementID *string    `db:"dispatch_entitlement_id" json:"-"`
	FailedAt              *time.Time `db:"failed_at" json:"-"`

	// ClaimUntil is when the processing lease expires.
	ClaimUntil *time.Time `db:"claim_until" json:"claim_until,omitempty"`

	// IdempotencyKey is the stable FC Execute key for this installment.
	IdempotencyKey string `db:"idempotency_key" json:"idempotency_key"`

	// FinancialSettlementInstructionID is the FC durable instruction id when known.
	FinancialSettlementInstructionID *string `db:"financial_settlement_instruction_id" json:"financial_settlement_instruction_id,omitempty"`

	// FinancialSettlementAttemptID is an optional FC attempt id.
	FinancialSettlementAttemptID *string `db:"financial_settlement_attempt_id" json:"financial_settlement_attempt_id,omitempty"`

	// Allocation and status are separate from the historical dispatch state.
	FinancialSettlementAllocationID *string         `db:"financial_settlement_allocation_id" json:"financial_settlement_allocation_id,omitempty"`
	PayoutStatusEvidence            json.RawMessage `db:"payout_status_evidence" json:"payout_status_evidence,omitempty"`
	PayoutStatusHistory             json.RawMessage `db:"payout_status_history" json:"payout_status_history,omitempty"`
	PayoutStatusConflict            bool            `db:"payout_status_conflict" json:"payout_status_conflict"`

	// LastErrorCode stores the last non-terminal failure code when applicable.
	LastErrorCode *string `db:"last_error_code" json:"last_error_code,omitempty"`

	// SucceededAt is when FC confirmed a successful payout.
	SucceededAt *time.Time `db:"succeeded_at" json:"succeeded_at,omitempty"`

	// Metadata holds optional non-column facts and adjustment notes.
	Metadata json.RawMessage `db:"metadata" json:"metadata"`

	// CreatedAt is when the row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the row was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// Validate checks installment row invariants.
func (i MerchantSettlementInstallment) Validate() error {
	const op = "model.MerchantSettlementInstallment.Validate"

	if i.PlanID.IsZero() || i.Sequence < 1 {
		return fmt.Errorf("%s: %w: plan/sequence", op, ErrInvalidMerchantSettlementInstallment)
	}

	if err := RateBPS(i.ShareBPS).Validate(); err != nil || i.ShareBPS == 0 {
		return fmt.Errorf("%s: %w: share_bps", op, ErrInvalidMerchantSettlementInstallment)
	}

	if err := ValidateNonNegativeAmountMinor(i.AmountMinor); err != nil {
		return fmt.Errorf("%s: %w: amount", op, ErrInvalidMerchantSettlementInstallment)
	}

	if i.DueAt.IsZero() || i.IdempotencyKey == "" {
		return fmt.Errorf("%s: %w: due_at/idempotency", op, ErrInvalidMerchantSettlementInstallment)
	}

	if !i.Status.IsValid() {
		return fmt.Errorf("%s: %w: status", op, ErrInvalidMerchantSettlementInstallment)
	}

	return nil
}
