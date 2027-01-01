package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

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

// ReleaseUndispatchedMerchantSettlementClaimParams fences the precise lease
// and durable financial command/journal identities before restoring its state.
type ReleaseUndispatchedMerchantSettlementClaimParams struct {
	ID              model.MerchantSettlementInstallmentID
	ClaimOwner      string
	ClaimGeneration int64
	CommandID       uuid.UUID
	ReceiptID       uuid.UUID
	BindingID       uuid.UUID
	ReviewReason    string
	// RetryAt defers the exact released, undispatched claim; nil preserves any existing schedule.
	RetryAt      *time.Time
	RetryReason  string
	CountFailure bool
	UpdatedAt    time.Time
}

// MerchantSettlementManualReviewAttempts is retained for historical test fixtures.
// The shared financial write budget is enforced against committed dispatch tokens.
const MerchantSettlementManualReviewAttempts = 8

// MerchantSettlementResultMismatch marks an identity or payload conflict.
// The worker must continue authoritative lookup without replaying Execute.
const MerchantSettlementResultMismatch = "manual_review_result_mismatch"

// MarkMerchantSettlementInstallmentSentParams records that a Financial Core
// instruction was accepted for a claimed installment.
type MarkMerchantSettlementInstallmentSentParams struct {
	// ID identifies the installment.
	ID model.MerchantSettlementInstallmentID

	// ClaimOwner and ClaimGeneration identify the precise dispatch lease.
	ClaimOwner      string
	ClaimGeneration int64
	// ReconcileGeneration fences an ACK from a status lookup or replay.
	// Zero belongs to the original dispatch, before reconciliation claims it.
	ReconcileGeneration   int
	DispatchMerchantID    string
	DispatchEntitlementID string
	ReconcileAt           time.Time

	// FinancialSettlementInstructionID and FinancialSettlementAttemptID are the
	// Financial Core identities of the accepted instruction.
	FinancialSettlementInstructionID *string
	FinancialSettlementAttemptID     *string
	FinancialSettlementAllocationID  *string

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// RecordMerchantSettlementPayoutStatusParams appends an exact FC observation
// to the original accepted payout. Timestamp precision is preserved in JSON.
type RecordMerchantSettlementPayoutStatusParams struct {
	ID                  model.MerchantSettlementInstallmentID
	Entry               json.RawMessage
	Evidence            json.RawMessage
	Conflict            bool
	ScheduleNext        bool
	NextReconcileAt     *time.Time
	ReconcileGeneration int
	UpdatedAt           time.Time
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
	ErrorCode                        string
	FailedAt                         time.Time
	FinancialSettlementInstructionID string
	FinancialSettlementAttemptID     string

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

	// LockCommercialCompletion checks and locks positive, exact checkout
	// completion for a fresh financial authorization while the caller owns the
	// plan and installment locks. It is not used by accepted payout recovery.
	LockCommercialCompletion(ctx context.Context, id model.MerchantSettlementInstallmentID) (bool, error)

	// ClaimDue atomically selects due installments with FOR UPDATE SKIP LOCKED
	// (pending or adjusted with due_at <= now, or claimed with an expired
	// lease) of pending or adjusted plans with payout-eligible contracts, exact
	// commercial checkout completion and no unapplied refund, marks them claimed for the owner
	// until the lease expiry, and returns them. Concurrent workers claim
	// disjoint rows. Financial Core must be called outside the claiming
	// transaction.
	ClaimDue(
		ctx context.Context,
		params ClaimDueMerchantSettlementInstallmentsParams,
	) ([]model.MerchantSettlementInstallment, error)

	// ReleaseUndispatchedClaim restores the original editable state for exactly
	// this generation and owner. No committed payout command, receipt, binding
	// or financial dispatch identity may exist. Caller holds plan/row locks.
	ReleaseUndispatchedClaim(context.Context, ReleaseUndispatchedMerchantSettlementClaimParams) (model.MerchantSettlementInstallment, error)

	// ClaimReconciliation reserves one batch of due status lookups.
	ClaimReconciliation(ctx context.Context, now time.Time, delay time.Duration, limit int) ([]model.MerchantSettlementInstallment, error)

	// RecordReconciliationMismatch stores only a non-sensitive triage code.
	RecordReconciliationMismatch(ctx context.Context, id model.MerchantSettlementInstallmentID, attempt int) error
	// RecordManualReview fences a non-sensitive review reason to the precise dispatched row.
	RecordManualReview(ctx context.Context, id model.MerchantSettlementInstallmentID, claimGeneration int64, reconcileGeneration int, reason string) (bool, error)

	// MarkSent moves a row claimed by params.ClaimOwner to sent and releases
	// the lease. A row that is not claimed by that owner is reported as a
	// conflict.
	MarkSent(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentSentParams,
	) (model.MerchantSettlementInstallment, error)

	// RecordPayoutStatus retains the original response and optionally advances
	// the latest authoritative evidence in the same locked transaction.
	RecordPayoutStatus(context.Context, RecordMerchantSettlementPayoutStatusParams) (model.MerchantSettlementInstallment, error)

	// MarkSucceeded records a validated authoritative success on a sent row.
	MarkSucceeded(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentSucceededParams,
	) (model.MerchantSettlementInstallment, error)

	// MarkFailed records validated, irreversible failure on a sent row.
	MarkFailed(
		ctx context.Context,
		params MarkMerchantSettlementInstallmentFailedParams,
	) (model.MerchantSettlementInstallment, error)

	// MarkCanceled moves an editable pending or adjusted row to canceled.
	MarkCanceled(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
		updatedAt time.Time,
	) (model.MerchantSettlementInstallment, error)

	// AdjustAmount revises a pending or adjusted row; dispatched attempts
	// are immutable regardless of their outcome.
	AdjustAmount(
		ctx context.Context,
		id model.MerchantSettlementInstallmentID,
		amountMinor uint64,
		updatedAt time.Time,
	) (model.MerchantSettlementInstallment, error)

	// UpdateStatus performs an editable pending/adjusted lifecycle change.
	// Claimed rows must use the fenced ReleaseUndispatchedClaim or MarkSent;
	// sent and terminal rows cannot be changed by this generic method.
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
