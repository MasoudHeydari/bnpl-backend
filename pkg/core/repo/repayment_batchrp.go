package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RepaymentBatchRow holds an immutable JSON assessment snapshot and mutable
// local orchestration metadata. It must not be interpreted as a monetary ledger.
type RepaymentBatchRow struct {
	ID                           uuid.UUID                  `db:"id"`
	CustomerID                   model.CustomerID           `db:"customer_id"`
	ExternalCustomerID           model.ExternalCustomerID   `db:"external_customer_id"`
	IdempotencyKey               string                     `db:"idempotency_key"`
	Snapshot                     []byte                     `db:"snapshot"`
	Currency                     model.Currency             `db:"currency"`
	TotalAmountMinor             uint64                     `db:"total_amount_minor"`
	Status                       model.RepaymentBatchStatus `db:"status"`
	FinancialCollectionPaymentID *string                    `db:"financial_collection_payment_id"`
	SnapshotFingerprint          *string                    `db:"snapshot_fingerprint"`
	SnapshotAcceptedAt           *time.Time                 `db:"snapshot_accepted_at"`
	SnapshotExpiresAt            *time.Time                 `db:"snapshot_expires_at"`
	ReleasedAt                   *time.Time                 `db:"released_at"`
	CreateRequest                []byte                     `db:"create_request"`
	ReleaseEvidence              []byte                     `db:"release_evidence"`
	PositiveEvidenceObserved     bool                       `db:"positive_evidence_observed"`
	LastAggregateRevision        int64                      `db:"last_aggregate_revision"`
	SnapshotRevision             int64                      `db:"snapshot_revision"`
	NextReconciliationAt         *time.Time                 `db:"next_reconciliation_at"`
	ReconciliationGeneration     int64                      `db:"reconciliation_generation"`
	ReconciliationFailures       int64                      `db:"reconciliation_consecutive_failures"`
	LastReasonCode               *string                    `db:"last_reason_code"`
	CreateFingerprint            string                     `db:"create_fingerprint"`
	Version                      int64                      `db:"version"`
	CreatedAt                    time.Time                  `db:"created_at"`
	UpdatedAt                    time.Time                  `db:"updated_at"`
}

// CollectionInstallmentPosting is one authorized, locked installment effect.
type CollectionInstallmentPosting struct {
	InstallmentID        model.InstallmentID
	ContractID           model.ContractID
	CreditAccountID      model.CreditAccountID
	PaidAmountMinor      uint64
	PrincipalAmountMinor uint64
	Currency             model.Currency
}

// RepaymentBatchQueryer loads batches without a network request.
type RepaymentBatchQueryer interface {
	GetByID(ctx context.Context, id uuid.UUID) (RepaymentBatchRow, error)
	GetByCustomerAndIdempotencyKey(ctx context.Context, customerID model.CustomerID, key string) (RepaymentBatchRow, error)
}

// CollectionReconciliationClaim fences the scheduling reservation independently
// of the authoritative financial result and the batch version.
type CollectionReconciliationClaim struct {
	BatchID             uuid.UUID `db:"batch_id"`
	Generation          int64     `db:"generation"`
	ClaimUntil          time.Time `db:"claim_until"`
	ConsecutiveFailures int64     `db:"consecutive_failures"`
}

// Matches checks the outstanding scheduling fence, including the previous
// failure count. A retry deadline can equal the old lease deadline.
func (c CollectionReconciliationClaim) Matches(row RepaymentBatchRow) bool {
	return row.ID == c.BatchID && row.ReconciliationGeneration == c.Generation &&
		row.ReconciliationFailures == c.ConsecutiveFailures && row.NextReconciliationAt != nil &&
		row.NextReconciliationAt.Equal(c.ClaimUntil)
}

// RepaymentBatchTxQueryer protects mutations with a database transaction.
// State changes use optimistic version checks and never overwrite a different
// Financial collection identity.
type RepaymentBatchTxQueryer interface {
	RepaymentBatchQueryer
	ClaimReconciliationDue(ctx context.Context, now, claimUntil time.Time, limit int) ([]CollectionReconciliationClaim, error)
	ScheduleReconciliationClaim(ctx context.Context, claim CollectionReconciliationClaim, retryAt time.Time, reason string) (applied bool, err error)
	LockByID(ctx context.Context, id uuid.UUID) (RepaymentBatchRow, error)
	ObserveAggregate(ctx context.Context, id uuid.UUID, expectedVersion, revision int64, positiveEvidence bool, at time.Time) (RepaymentBatchRow, error)
	// RecordReversalObservations requires the batch row lock. Append-only facts
	// are independent of the mutable provider lifecycle and economic posting.
	RecordReversalObservations(
		ctx context.Context,
		id uuid.UUID,
		aggregateRevision int64,
		observations []RepaymentBatchReversalObservation,
		at time.Time,
	) (identityConflict bool, err error)
	// LatestReversalRevision fences a later clean posting against same/older
	// contradictory evidence, even across a committed observation and restart.
	LatestReversalRevision(ctx context.Context, id uuid.UUID) (int64, error)
	Create(ctx context.Context, row RepaymentBatchRow, installmentIDs []model.InstallmentID, businessLocation *time.Location) (RepaymentBatchRow, error)
	Advance(
		ctx context.Context, id uuid.UUID, expectedVersion int64, status model.RepaymentBatchStatus,
		financialID *string, revision int64, nextPoll *time.Time, reason *string, at time.Time, resetReconciliation bool) (RepaymentBatchRow, error)
	// BindAcceptance records exact first FC snapshot identity.
	BindAcceptance(ctx context.Context, id uuid.UUID, expectedVersion int64, financialID string, revision int64, fingerprint string, acceptedAt, expiresAt, at time.Time) (RepaymentBatchRow, error)
	RecordRelease(ctx context.Context, id uuid.UUID, expectedVersion int64, financialID string, revision, aggregateRevision int64, evidence []byte, releasedAt, at time.Time) (RepaymentBatchRow, error)
	AuthorizeCreate(ctx context.Context, id uuid.UUID) error
	// ReleaseClaims logically releases active installment claims for a terminal
	// batch. Runtime never deletes claim history.
	ReleaseClaims(ctx context.Context, id uuid.UUID, at time.Time) error
	// VerifySettlementEvidence compares an observation with the existing
	// immutable posting without inserting or changing a settlement.
	VerifySettlementEvidence(ctx context.Context, batchID uuid.UUID, financialID string, revision int64,
		currency model.Currency, amount uint64, postedAt time.Time, evidence RepaymentBatchSettlementEvidence) error
	// RecordSettlement persists immutable FC posting evidence before local
	// installment MarkPaid. Replays of an already-recorded batch are no-ops.
	RecordSettlement(
		ctx context.Context,
		settlementID uuid.UUID,
		batchID uuid.UUID,
		financialCollectionPaymentID string,
		snapshotRevision int64,
		currency model.Currency,
		totalAmountMinor uint64,
		postedAt time.Time,
		createdAt time.Time,
		evidence RepaymentBatchSettlementEvidence,
		allocations []RepaymentBatchSettlementAllocation,
	) error
}

// ErrRepaymentBatchSettlementEvidenceMismatch distinguishes a mismatched
// original posting from infrastructure failures while observing it.
var ErrRepaymentBatchSettlementEvidenceMismatch = errors.New("authoritative settlement evidence changed")

// RepaymentBatchReversalObservation is one canonical append-only FC observation.
// A nil ReversalID identifies aggregate status/evidence, not an invented reversal.
type RepaymentBatchReversalObservation struct {
	ReversalID          *string         `json:"reversal_id"`
	IdentityFingerprint *string         `json:"identity_fingerprint"`
	EvidenceFingerprint string          `json:"evidence_fingerprint"`
	Evidence            json.RawMessage `json:"evidence"`
}

// RepaymentBatchSettlementEvidence retains the actual FC receipt and allocation
// identity. The selected technical attempt is independent of the applied one.
type RepaymentBatchSettlementEvidence struct {
	ReceiptID *string
	Payload   []byte
}

// RepaymentBatchSettlementAllocation is one installment extinguished by an
// authoritative FC CollectionPayment posting.
type RepaymentBatchSettlementAllocation struct {
	ID               uuid.UUID
	InstallmentID    model.InstallmentID
	AmountMinor      uint64
	Currency         model.Currency
	PostingReference string
}

type RepaymentBatch interface {
	Conn(Conn) RepaymentBatchQueryer
	Tx(Tx) RepaymentBatchTxQueryer
}
