package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantSettlementAdjustment binds the durable refund/recovery queue to the caller's transaction.
type MerchantSettlementAdjustment interface {
	Tx(Tx) MerchantSettlementAdjustmentTxQueryer
}

// MerchantSettlementAdjustmentTxQueryer owns durable inbox and recovery state.
type MerchantSettlementAdjustmentTxQueryer interface {
	SummaryByPlanID(context.Context, model.MerchantSettlementPlanID) (model.MerchantSettlementAdjustmentSummary, error)
	InsertAdjustment(context.Context, model.MerchantSettlementAdjustment) (model.MerchantSettlementAdjustment, error)
	FindAdjustment(context.Context, string) (model.MerchantSettlementAdjustment, error)
	ClaimRecoveries(context.Context, ClaimMerchantRecoveries) ([]model.MerchantSettlementAdjustment, error)
	AuthorizeRecoveryDispatch(context.Context, model.MerchantSettlementAdjustmentID, int64, time.Time) (bool, error)
	SuppressInvalidPendingRecoveries(context.Context, model.MerchantSettlementPlanID, time.Time) error
	ResolveRecovery(context.Context, ResolveMerchantRecovery) (bool, error)
	InsertRefund(context.Context, model.AuthoritativeMerchantRefund) (bool, error)
	FindRefund(context.Context, model.AuthoritativeMerchantRefund) (model.AuthoritativeMerchantRefund, error)
	DueRefunds(context.Context, time.Time, int) ([]model.AuthoritativeMerchantRefund, error)
	LockRefund(context.Context, string) (model.AuthoritativeMerchantRefund, error)
	MarkRefund(context.Context, MarkMerchantRefund) error
}

// ClaimMerchantRecoveries bounds recovery claims and establishes their lease expiration.
type ClaimMerchantRecoveries struct {
	Now        time.Time
	LeaseUntil time.Time
	Limit      int
	// ObserveOnly leaves unclaimed recovery commands pending without dispatching them.
	ObserveOnly bool
}

// ResolveMerchantRecovery records an outcome only for the matching recovery lease generation.
type ResolveMerchantRecovery struct {
	ID                      model.MerchantSettlementAdjustmentID
	ClaimGeneration         int64
	State                   model.MerchantRecoveryState
	FinancialAdjustmentID   *string
	AuthoritativeResultRef  *string
	AuthoritativeOccurredAt *time.Time
	NextAttemptAt           time.Time
	Now                     time.Time
}

// MarkMerchantRefund marks a refund applied or defers it to another processing attempt.
type MarkMerchantRefund struct {
	EventID       string
	NextAttemptAt time.Time
	AppliedAt     *time.Time
}
