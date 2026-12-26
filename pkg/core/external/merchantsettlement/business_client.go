package merchantsettlement

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// NewPositionCommand is the FC wire-boundary command for an explicitly new position.
// Its IDs must already be durable; this adapter never generates or recovers them.
type NewPositionCommand struct {
	RequestID     uuid.UUID
	PositionID    uuid.UUID
	EntitlementID string
	MerchantID    model.ExternalMerchantID
}

// SettlementPosition is the FC acceptance reference, not a current eligibility check.
type SettlementPosition struct {
	ID      uuid.UUID
	Version int64
}

// PositionLookupOutcome distinguishes a current eligible position from the two
// normal negative outcomes. A transport failure is never NoActivePosition.
type PositionLookupOutcome string

const (
	PositionLookupActive     PositionLookupOutcome = "active"
	PositionLookupNoActive   PositionLookupOutcome = "no_active_position"
	PositionLookupIneligible PositionLookupOutcome = "active_position_ineligible"
)

// PositionLookupResult is FC's observation for the queried entitlement, not an
// activation receipt or a reservation. The caller must not infer the FC scope.
type PositionLookupResult struct {
	Outcome  PositionLookupOutcome
	Position SettlementPosition
}

func (r PositionLookupResult) IsValid() bool {
	switch r.Outcome {
	case PositionLookupActive:
		return r.Position.ID != uuid.Nil && r.Position.Version > 0

	case PositionLookupNoActive, PositionLookupIneligible:
		return r.Position.ID == uuid.Nil && r.Position.Version == 0

	default:
		return false
	}
}

// PositionLookupClient is a read-only FC authority, keyed by entitlement.
type PositionLookupClient interface {
	LookupSettlementPosition(context.Context, model.ExternalMerchantEntitlementID) (PositionLookupResult, error)
}

// SettlementCommand contains the exact persisted FC write facts for one attempt.
// Retries must reuse the entire command, including RequestID and ProviderCode.
type SettlementCommand struct {
	RequestID     uuid.UUID
	EntitlementID string
	MerchantID    model.ExternalMerchantID
	AmountMinor   int64
	Currency      model.Currency
	SourceType    string
	SourceID      string
	SourceVersion int64
	Position      SettlementPosition
	Destination   model.SettlementDestinationReference
	ProviderCode  string
}

// SettlementAcceptance identifies the accepted request, not the result of a bank payout.
type SettlementAcceptance struct {
	AllocationID    string
	PayoutID        string
	PayoutAttemptID string
}

// Normalize validates opaque FC acceptance UUIDs individually. Valid partial
// facts are retained for authoritative replay instead of asserting success.
func (a SettlementAcceptance) Normalize() (SettlementAcceptance, bool) {
	canonical := func(raw string) string {
		if uuid.Validate(raw) != nil {
			return ""
		}

		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return ""
		}

		return id.String()
	}
	a = SettlementAcceptance{
		AllocationID:    canonical(a.AllocationID),
		PayoutID:        canonical(a.PayoutID),
		PayoutAttemptID: canonical(a.PayoutAttemptID),
	}
	return a, a.AllocationID != "" && a.PayoutID != "" && a.PayoutAttemptID != ""
}

// BusinessSettlementClient uses the official BusinessSettlement contract. Its receipts
// acknowledge a command, not payout finality.
type BusinessSettlementClient interface {
	PositionLookupClient
	ActivateNewPosition(context.Context, NewPositionCommand) (SettlementPosition, error)
	RequestSettlement(context.Context, SettlementCommand) (SettlementAcceptance, error)
}
