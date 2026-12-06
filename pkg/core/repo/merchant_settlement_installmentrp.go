package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreateMerchantSettlementInstallmentParams carries the facts of a new
// scheduled settlement share.
type CreateMerchantSettlementInstallmentParams struct {
	// PlanID is the owning settlement plan.
	PlanID model.MerchantSettlementPlanID

	// Sequence is the 1-based position within the plan.
	Sequence int

	// ShareBPS is the share of the plan net in basis points.
	ShareBPS int

	// AmountMinor is the payout amount of this share.
	AmountMinor uint64

	// DueAt is the scheduled payout instant, computed once at planning time.
	DueAt time.Time

	// Status is the initial lifecycle status, normally pending.
	Status model.MerchantSettlementInstallmentStatus

	// IdempotencyKey is stable across every Financial Core retry.
	IdempotencyKey string

	// Metadata carries optional structured evidence; nil is stored as {}.
	Metadata json.RawMessage

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// ClaimDueMerchantSettlementInstallmentsParams carries a worker claim request.
type ClaimDueMerchantSettlementInstallmentsParams struct {
	// Now is the business time used to decide which rows are due and which
	// leases have expired.
	Now time.Time

	// ClaimOwner identifies the claiming worker.
	ClaimOwner string

	// ClaimUntil is the lease expiry written to every claimed row.
	ClaimUntil time.Time

	// Limit bounds the number of claimed rows and must be positive.
	Limit int
}

// MarkMerchantSettlementInstallmentSentParams records that a Financial Core
// instruction was accepted for a claimed installment.
type MarkMerchantSettlementInstallmentSentParams struct {
	// ID identifies the installment.
	ID model.MerchantSettlementInstallmentID

	// ClaimOwner must match the current lease owner (fencing).
	ClaimOwner string

	// FinancialSettlementInstructionID and FinancialSettlementAttemptID are the
	// Financial Core identities of the accepted instruction.
	FinancialSettlementInstructionID *string
	FinancialSettlementAttemptID     *string

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MarkMerchantSettlementInstallmentSucceededParams records the authoritative
// Financial Core success of an installment.
type MarkMerchantSettlementInstallmentSucceededParams struct {
	// ID identifies the installment.
	ID model.MerchantSettlementInstallmentID

	// FinancialSettlementInstructionID and FinancialSettlementAttemptID replace
	// the stored Financial Core identities when non-nil.
	FinancialSettlementInstructionID *string
	FinancialSettlementAttemptID     *string

	// SucceededAt is the Financial Core settlement instant.
	SucceededAt time.Time

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MarkMerchantSettlementInstallmentFailedParams records a failed attempt.
type MarkMerchantSettlementInstallmentFailedParams struct {
	// ID identifies the installment.
	ID model.MerchantSettlementInstallmentID

	// ErrorCode is the stable machine code of the failure.
	ErrorCode string

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MerchantSettlementInstallmentQueryer defines read-only settlement installment operations.
type MerchantSettlementInstallmentQueryer interface {
	// GetByID returns the installment identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
	) (model.MerchantSettlementInstallment, error)

	// ListByPlanID returns a plan's installments ordered by sequence. An empty
	// result is not an error.
	ListByPlanID(
		ctx context.Context,
		planID model.MerchantSettlementPlanID,
	) ([]model.MerchantSettlementInstallment, error)

	// ListDue returns claimable installments (pending or adjusted and due, or
	// claimed with an expired lease) of pending or adjusted plans ordered by
	// due_at, id without locking them. At most limit rows are returned and
	// limit must be positive. An empty result is not an error.
	ListDue(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.MerchantSettlementInstallment, error)

	// ListSent returns installments in sent status whose last update is at or
	// before updatedBefore, ordered by updated_at, id, for Financial Core
	// status reconciliation. At most limit rows are returned and limit must be
	// positive. An empty result is not an error.
	ListSent(
		ctx context.Context,
		updatedBefore time.Time,
		limit int,
	) ([]model.MerchantSettlementInstallment, error)
}

// MerchantSettlementInstallmentConnQueryer exposes settlement installment operations on a connection.
type MerchantSettlementInstallmentConnQueryer interface {
	// MerchantSettlementInstallmentQueryer provides shared installment query operations.
	MerchantSettlementInstallmentQueryer
}

// MerchantSettlementInstallmentTxQueryer exposes transaction-scoped settlement installment operations.
type MerchantSettlementInstallmentTxQueryer interface {
	// MerchantSettlementInstallmentQueryer provides shared installment query operations.
	MerchantSettlementInstallmentQueryer

	// Create stores a new installment inside the current transaction. A
	// duplicate (plan, sequence) or idempotency key is reported as a conflict.
	Create(
		ctx context.Context,
		params CreateMerchantSettlementInstallmentParams,
	) (model.MerchantSettlementInstallment, error)

	// LockByID returns the installment and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
	) (model.MerchantSettlementInstallment, error)

	// ClaimDue atomically selects due installments with FOR UPDATE SKIP LOCKED
	// (pending or adjusted with due_at <= now, or claimed with an expired
	// lease) of pending or adjusted plans, marks them claimed for the owner
	// until the lease expiry, and returns them. Concurrent workers claim
	// disjoint rows. Financial Core must be called outside the claiming
	// transaction.
	ClaimDue(
		ctx context.Context,
		params ClaimDueMerchantSettlementInstallmentsParams,
	) ([]model.MerchantSettlementInstallment, error)

	// MarkSent moves a row claimed by params.ClaimOwner to sent and releases
	// the lease. A row that is not claimed by that owner is reported as a
	// conflict.
	MarkSent(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentSentParams,
	) (model.MerchantSettlementInstallment, error)

	// MarkSucceeded moves a claimed, sent, or failed row to succeeded and
	// releases any lease. Marking an already succeeded row is a conflict.
	MarkSucceeded(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentSucceededParams,
	) (model.MerchantSettlementInstallment, error)

	// MarkFailed moves a claimed or sent row to failed, records the error
	// code, and releases any lease. Failed rows are not re-claimed until
	// UpdateStatus resets them to pending.
	MarkFailed(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentFailedParams,
	) (model.MerchantSettlementInstallment, error)

	// MarkCanceled moves a pending, adjusted, or failed row to canceled. Rows
	// that are claimed, sent, or succeeded are reported as a conflict.
	MarkCanceled(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
		updatedAt time.Time,
	) (model.MerchantSettlementInstallment, error)

	// AdjustAmount revises the amount of a pending, adjusted, or failed row
	// and marks it adjusted. Claimed, sent, succeeded, and canceled rows are
	// reported as a conflict because successful amounts are never rewritten.
	AdjustAmount(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
		amountMinor uint64,
		updatedAt time.Time,
	) (model.MerchantSettlementInstallment, error)

	// UpdateStatus performs a lifecycle change that needs no extra evidence
	// (pending, failed, canceled, or adjusted) and releases any lease. Targets
	// claimed, sent, and succeeded must use ClaimDue, MarkSent, and
	// MarkSucceeded. Rows that are succeeded or canceled cannot change.
	UpdateStatus(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
		status model.MerchantSettlementInstallmentStatus,
		updatedAt time.Time,
	) (model.MerchantSettlementInstallment, error)
}

// MerchantSettlementInstallment persists scheduled merchant settlement shares.
type MerchantSettlementInstallment interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantSettlementInstallmentConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantSettlementInstallmentTxQueryer
}
