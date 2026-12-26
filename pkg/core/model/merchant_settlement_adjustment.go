package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantSettlementAdjustmentID identifies one immutable commercial revision.
type MerchantSettlementAdjustmentID uuid.UUID

// ParseMerchantSettlementAdjustmentID parses a settlement adjustment UUID.
func ParseMerchantSettlementAdjustmentID(value string) (MerchantSettlementAdjustmentID, error) {
	const op = "model.ParseMerchantSettlementAdjustmentID"
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantSettlementAdjustmentID{}, fmt.Errorf("%s: %w", op, err)
	}

	return MerchantSettlementAdjustmentID(id), nil
}

// UUID returns the underlying identifier for persistence and wire boundaries.
func (id MerchantSettlementAdjustmentID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical UUID text.
func (id MerchantSettlementAdjustmentID) String() string { return id.UUID().String() }

// IsZero reports whether the identifier is unset.
func (id MerchantSettlementAdjustmentID) IsZero() bool { return id.UUID() == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id MerchantSettlementAdjustmentID) MarshalText() ([]byte, error) {
	return id.UUID().MarshalText()
}

// UnmarshalText decodes canonical UUID text.
func (id *MerchantSettlementAdjustmentID) UnmarshalText(data []byte) error {
	var parsed uuid.UUID
	if err := parsed.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantSettlementAdjustmentID(parsed)
	return nil
}

// Scan decodes the identifier from a database value.
func (id *MerchantSettlementAdjustmentID) Scan(src any) error {
	var parsed uuid.UUID
	if err := parsed.Scan(src); err != nil {
		return err
	}

	*id = MerchantSettlementAdjustmentID(parsed)
	return nil
}

// Value returns the database representation of the identifier.
func (id MerchantSettlementAdjustmentID) Value() (driver.Value, error) { return id.UUID().Value() }

// MerchantRecoveryState distinguishes request acceptance from money movement.
type MerchantRecoveryState string

// Supported merchant recovery states separate local reconciliation from authoritative results.
const (
	MerchantRecoveryNotRequired  MerchantRecoveryState = "not_required"
	MerchantRecoveryPending      MerchantRecoveryState = "pending"
	MerchantRecoveryAccepted     MerchantRecoveryState = "accepted"
	MerchantRecoveryUnresolved   MerchantRecoveryState = "unresolved"
	MerchantRecoverySucceeded    MerchantRecoveryState = "succeeded"
	MerchantRecoveryFailed       MerchantRecoveryState = "failed"
	MerchantRecoveryManualReview MerchantRecoveryState = "manual_review"
)

// MerchantSettlementAdjustment freezes the financial instruction and commercial revision.
type MerchantSettlementAdjustment struct {
	ID                           MerchantSettlementAdjustmentID `db:"id"`
	PlanID                       MerchantSettlementPlanID       `db:"plan_id"`
	ContractID                   ContractID                     `db:"contract_id"`
	CommandKey                   string                         `db:"command_key"`
	Fingerprint                  []byte                         `db:"fingerprint"`
	ReasonCode                   string                         `db:"reason_code"`
	ExternalMerchantID           ExternalMerchantID             `db:"external_merchant_id"`
	MerchantEntitlementID        string                         `db:"merchant_entitlement_id"`
	Currency                     Currency                       `db:"currency"`
	OriginalGrossAmountMinor     uint64                         `db:"original_gross_amount_minor"`
	PriorGrossAmountMinor        uint64                         `db:"prior_gross_amount_minor"`
	RevisedGrossAmountMinor      uint64                         `db:"revised_gross_amount_minor"`
	CommissionRateBPS            RateBPS                        `db:"commission_rate_bps"`
	RevisedCommissionAmountMinor uint64                         `db:"revised_commission_amount_minor"`
	RevisedNetAmountMinor        uint64                         `db:"revised_net_amount_minor"`
	PaidAmountMinor              uint64                         `db:"paid_amount_minor"`
	RecoverableAmountMinor       uint64                         `db:"recoverable_amount_minor"`
	RecoveryDeltaAmountMinor     uint64                         `db:"recovery_delta_amount_minor"`
	ManualPayableAmountMinor     uint64                         `db:"manual_payable_amount_minor"`
	FinancialIdempotencyKey      string                         `db:"financial_idempotency_key"`
	State                        MerchantRecoveryState          `db:"state"`
	FinancialAdjustmentID        *string                        `db:"financial_adjustment_id"`
	AuthoritativeResultRef       *string                        `db:"authoritative_result_ref"`
	AuthoritativeOccurredAt      *time.Time                     `db:"authoritative_occurred_at"`
	DispatchAuthorizedAt         *time.Time                     `db:"dispatch_authorized_at"`
	ClaimGeneration              int64                          `db:"claim_generation"`
	NextAttemptAt                time.Time                      `db:"next_attempt_at"`
	CreatedAt                    time.Time                      `db:"created_at"`
	UpdatedAt                    time.Time                      `db:"updated_at"`
}

// AuthoritativeMerchantRefund is an immutable Financial Core event normalized at ingress.
type AuthoritativeMerchantRefund struct {
	EventID                   string             `db:"event_id"`
	RefundID                  string             `db:"refund_id"`
	ContractID                ContractID         `db:"contract_id"`
	Revision                  int64              `db:"revision"`
	FinancialRefundRef        string             `db:"financial_refund_ref"`
	ExternalMerchantID        ExternalMerchantID `db:"external_merchant_id"`
	Currency                  Currency           `db:"currency"`
	RemainingGrossAmountMinor uint64             `db:"remaining_gross_amount_minor"`
	ReasonCode                string             `db:"reason_code"`
	OccurredAt                time.Time          `db:"occurred_at"`
	CorrelationID             string             `db:"correlation_id"`
	Fingerprint               []byte             `db:"fingerprint"`
	CreatedAt                 time.Time          `db:"created_at"`
	NextAttemptAt             time.Time          `db:"next_attempt_at"`
	AppliedAt                 *time.Time         `db:"applied_at"`
}

// MerchantSettlementAdjustmentSummary combines the latest revision and authoritative recovery totals.
type MerchantSettlementAdjustmentSummary struct {
	Latest *MerchantSettlementAdjustment
	// RequestedAmountMinor is durably reserved for dispatch. It does not
	// establish any external call occurred, especially after a process crash.
	RequestedAmountMinor uint64 `db:"requested_amount_minor"`
	// AcceptedAmountMinor counts correlated provider acknowledgement without
	// conclusively failed commands; it is not proof of economic recovery.
	AcceptedAmountMinor    uint64 `db:"accepted_amount_minor"`
	SucceededAmountMinor   uint64 `db:"succeeded_amount_minor"`
	OutstandingAmountMinor uint64 `db:"outstanding_amount_minor"`
	// PendingAmountMinor is not yet durably authorized for dispatch.
	PendingAmountMinor uint64 `db:"pending_amount_minor"`
	// DispatchedExposureAmountMinor includes succeeded and potentially sent commands, excluding definitively failed recovery.
	DispatchedExposureAmountMinor uint64 `db:"dispatched_exposure_amount_minor"`
	NeedsReview                   bool   `db:"needs_review"`

	// CancellationRequiresReview means previously dispatched recovery may
	// economically overlap a new reversal; resolved success is not proof that
	// Financial Core deducts that recovery from the proposed reversal.
	CancellationRequiresReview bool `db:"cancellation_requires_review"`
}
