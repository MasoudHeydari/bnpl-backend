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

// PointClient uses the official BusinessSettlement contract. Its receipts
// acknowledge a command, not payout finality.
type PointClient interface {
	ActivateNewPosition(context.Context, NewPositionCommand) (SettlementPosition, error)
	RequestSettlement(context.Context, SettlementCommand) (SettlementAcceptance, error)
}
