// Package repaymentbatchrp persists BNPL's durable FC-v2 batch snapshots.
// It never directly writes Financial ledger facts.
package repaymentbatchrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type Repo struct{}

func New() *Repo { return &Repo{} }

var _ repo.RepaymentBatch = (*Repo)(nil)

type connQueryer struct{ *postgres.Conn }
type txQueryer struct{ *postgres.Tx }

var _ repo.RepaymentBatchQueryer = (*connQueryer)(nil)
var _ repo.RepaymentBatchTxQueryer = (*txQueryer)(nil)

func (r *Repo) Conn(c repo.Conn) repo.RepaymentBatchQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}
func (r *Repo) Tx(t repo.Tx) repo.RepaymentBatchTxQueryer { return txQueryer{Tx: postgres.MustTx(t)} }

func (q connQueryer) GetByID(ctx context.Context, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	return GetByID(ctx, q.Conn, id)
}
func (q connQueryer) GetByCustomerAndIdempotencyKey(ctx context.Context, id model.CustomerID, key string) (repo.RepaymentBatchRow, error) {
	return GetByCustomerAndIdempotencyKey(ctx, q.Conn, id, key)
}
func (q txQueryer) GetByID(ctx context.Context, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	return GetByID(ctx, q.Tx, id)
}
func (q txQueryer) LockByID(ctx context.Context, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	return LockByID(ctx, q.Tx, id)
}
func (q txQueryer) GetByCustomerAndIdempotencyKey(ctx context.Context, id model.CustomerID, key string) (repo.RepaymentBatchRow, error) {
	return GetByCustomerAndIdempotencyKey(ctx, q.Tx, id, key)
}
func (q txQueryer) ClaimReconciliationDue(ctx context.Context, now, claimUntil time.Time, limit int) ([]repo.CollectionReconciliationClaim, error) {
	return ClaimReconciliationDue(ctx, q.Tx, now, claimUntil, limit)
}

func (q txQueryer) ScheduleReconciliationClaim(ctx context.Context, claim repo.CollectionReconciliationClaim, retryAt time.Time, reason string) (bool, error) {
	return ScheduleReconciliationClaim(ctx, q.Tx, claim, retryAt, reason)
}

func (q txQueryer) Create(ctx context.Context, row repo.RepaymentBatchRow, ids []model.InstallmentID, businessLocation *time.Location) (repo.RepaymentBatchRow, error) {
	return Create(ctx, q.Tx, row, ids, businessLocation)
}
func (q txQueryer) Advance(ctx context.Context, id uuid.UUID, version int64, status model.RepaymentBatchStatus,
	financialID *string, revision int64, nextPoll *time.Time, reason *string, now time.Time, resetReconciliation bool) (repo.RepaymentBatchRow, error) {
	return Advance(
		ctx,
		q.Tx,
		id,
		version,
		status,
		financialID,
		revision,
		nextPoll,
		reason,
		now,
		resetReconciliation,
	)
}
func (q txQueryer) ReleaseClaims(ctx context.Context, id uuid.UUID, at time.Time) error {
	return ReleaseClaims(ctx, q.Tx, id, at)
}

func (q txQueryer) BindStart(ctx context.Context, id uuid.UUID, key, fingerprint string, request []byte, at, pollAt time.Time) (repo.RepaymentBatchRow, error) {
	return BindStart(
		ctx,
		q.Tx,
		id,
		key,
		fingerprint,
		request,
		at,
		pollAt,
	)
}

func (q txQueryer) VerifySettlementEvidence(ctx context.Context, batchID uuid.UUID, financialID string, revision int64,
	currency model.Currency, amount uint64, postedAt time.Time, evidence repo.RepaymentBatchSettlementEvidence) error {
	return VerifySettlementEvidence(ctx, q.Tx, batchID, financialID, revision, currency, amount, postedAt, evidence)
}

func (q txQueryer) RecordSettlement(
	ctx context.Context,
	settlementID uuid.UUID,
	batchID uuid.UUID,
	financialCollectionPaymentID string,
	snapshotRevision int64,
	currency model.Currency,
	totalAmountMinor uint64,
	postedAt time.Time,
	createdAt time.Time,
	evidence repo.RepaymentBatchSettlementEvidence,
	allocations []repo.RepaymentBatchSettlementAllocation,
) error {
	wire := make([]SettlementAllocation, 0, len(allocations))
	for _, alloc := range allocations {
		wire = append(wire, SettlementAllocation{
			ID:               alloc.ID,
			InstallmentID:    alloc.InstallmentID,
			AmountMinor:      alloc.AmountMinor,
			Currency:         alloc.Currency,
			PostingReference: alloc.PostingReference,
		})
	}

	return RecordSettlement(
		ctx,
		q.Tx,
		settlementID,
		batchID,
		financialCollectionPaymentID,
		snapshotRevision,
		currency,
		totalAmountMinor,
		postedAt,
		createdAt,
		evidence,
		wire,
	)
}

func (q txQueryer) BindAcceptance(ctx context.Context, id uuid.UUID, version int64, financialID string, revision int64, fingerprint string, acceptedAt, expiresAt, at time.Time) (repo.RepaymentBatchRow, error) {
	return BindAcceptance(ctx, q.Tx, id, version, financialID, revision, fingerprint, acceptedAt, expiresAt, at)
}
func (q txQueryer) RecordRelease(ctx context.Context, id uuid.UUID, version int64, financialID string, revision int64, releasedAt, at time.Time) (repo.RepaymentBatchRow, error) {
	return RecordRelease(ctx, q.Tx, id, version, financialID, revision, releasedAt, at)
}

func (q txQueryer) ObserveAggregate(ctx context.Context, id uuid.UUID, expectedVersion, revision int64, at time.Time) (repo.RepaymentBatchRow, error) {
	return ObserveAggregate(ctx, q.Tx, id, expectedVersion, revision, at)
}

func (q txQueryer) RecordReversalObservations(
	ctx context.Context,
	id uuid.UUID,
	aggregateRevision int64,
	observations []repo.RepaymentBatchReversalObservation,
	at time.Time,
) (bool, error) {
	return RecordReversalObservations(
		ctx,
		q.Tx,
		id,
		aggregateRevision,
		observations,
		at,
	)
}

func (q txQueryer) LatestReversalRevision(ctx context.Context, id uuid.UUID) (int64, error) {
	return LatestReversalRevision(ctx, q.Tx, id)
}
