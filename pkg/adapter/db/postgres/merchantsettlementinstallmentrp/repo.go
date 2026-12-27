package merchantsettlementinstallmentrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant settlement installment repository contract.
var _ repo.MerchantSettlementInstallment = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant settlement installment
// repository. It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant settlement installment repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantSettlementInstallmentConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantSettlementInstallmentTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant settlement installment connection queryer.
var _ repo.MerchantSettlementInstallmentConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant settlement installment transaction queryer.
var _ repo.MerchantSettlementInstallmentTxQueryer = (*txQueryer)(nil)

func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	return GetByID(ctx, q.Conn, id)
}

func (q connQueryer) ListByPlanID(
	ctx context.Context,
	planID model.MerchantSettlementPlanID,
) ([]model.MerchantSettlementInstallment, error) {
	return ListByPlanID(ctx, q.Conn, planID)
}

func (q connQueryer) ListDue(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	return ListDue(ctx, q.Conn, now, limit)
}

func (q connQueryer) ListSent(
	ctx context.Context,
	updatedBefore time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	return ListSent(ctx, q.Conn, updatedBefore, limit)
}

func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) ListByPlanID(
	ctx context.Context,
	planID model.MerchantSettlementPlanID,
) ([]model.MerchantSettlementInstallment, error) {
	return ListByPlanID(ctx, q.Tx, planID)
}

func (q txQueryer) ListDue(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	return ListDue(ctx, q.Tx, now, limit)
}

func (q txQueryer) ListSent(
	ctx context.Context,
	updatedBefore time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	return ListSent(ctx, q.Tx, updatedBefore, limit)
}

func (q txQueryer) Create(
	ctx context.Context,
	params repo.CreateMerchantSettlementInstallmentParams,
) (model.MerchantSettlementInstallment, error) {
	return Create(ctx, q.Tx, params)
}

func (q txQueryer) LockByID(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	return LockByID(ctx, q.Tx, id)
}

func (q txQueryer) LockCommercialCompletion(ctx context.Context, id model.MerchantSettlementInstallmentID) (bool, error) {
	return LockCommercialCompletion(ctx, q.Tx, id)
}

func (q txQueryer) ClaimDue(
	ctx context.Context,
	params repo.ClaimDueMerchantSettlementInstallmentsParams,
) ([]model.MerchantSettlementInstallment, error) {
	return ClaimDue(ctx, q.Tx, params)
}

func (q txQueryer) ReleaseUndispatchedClaim(
	ctx context.Context,
	params repo.ReleaseUndispatchedMerchantSettlementClaimParams,
) (model.MerchantSettlementInstallment, error) {
	return ReleaseUndispatchedClaim(ctx, q.Tx, params)
}

func (q txQueryer) ClaimReconciliation(
	ctx context.Context,
	now time.Time,
	delay time.Duration,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	return ClaimReconciliation(ctx, q.Tx, now, delay, limit)
}

func (q txQueryer) RecordReconciliationMismatch(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
	attempt int,
) error {
	const op = "merchantsettlementinstallmentrp.RecordReconciliationMismatch"

	_, err := q.Exec(
		ctx,
		`UPDATE merchant_settlement_installments
SET last_error_code = $3
WHERE id = $1 AND status = 'sent' AND reconcile_attempt_count = $2`,
		id,
		attempt,
		repo.MerchantSettlementResultMismatch,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// RecordManualReview changes diagnostics only, never a financial outcome.
func (q txQueryer) RecordManualReview(ctx context.Context, id model.MerchantSettlementInstallmentID, claimGeneration int64, reconcileGeneration int, reason string) (bool, error) {
	const op = "merchantsettlementinstallmentrp.RecordManualReview"
	affected, err := q.Exec(ctx, `UPDATE merchant_settlement_installments
SET last_error_code = $4
WHERE id = $1 AND claim_generation = $2 AND reconcile_attempt_count = $3
	AND status IN ('sent', 'succeeded')
	AND last_error_code IS DISTINCT FROM $4
	AND (last_error_code IS DISTINCT FROM 'manual_review_result_mismatch' OR $4 = 'manual_review_result_mismatch')`,
		id, claimGeneration, reconcileGeneration, reason)
	if err != nil {
		return false, fmt.Errorf("%s: %w", op, err)
	}
	if affected == 1 {
		return true, nil
	}
	// Distinguish an obsolete generation/state or duplicate/stronger
	// review from an unexpected refused update. Neither is counted as a
	// newly persisted review.
	current, lockErr := q.LockByID(ctx, id)
	if cerr.IsCode(lockErr, cerr.CodeResourceNotFound) {
		return false, nil
	}
	if lockErr != nil {
		return false, lockErr
	}
	if current.ClaimGeneration != claimGeneration || current.ReconcileAttemptCount != reconcileGeneration ||
		(current.Status != model.SentMerchantSettlementInstallmentStatus && current.Status != model.SucceededMerchantSettlementInstallmentStatus) {
		return false, nil
	}
	if current.LastErrorCode != nil && (*current.LastErrorCode == reason || *current.LastErrorCode == repo.MerchantSettlementResultMismatch) {
		return false, nil
	}
	return false, cerr.Conflict(fmt.Errorf("%s: matching review update refused", op))
}

func (q txQueryer) MarkSent(
	ctx context.Context,
	params repo.MarkMerchantSettlementInstallmentSentParams,
) (model.MerchantSettlementInstallment, error) {
	return MarkSent(ctx, q.Tx, params)
}

func (q txQueryer) MarkSucceeded(
	ctx context.Context,
	params repo.MarkMerchantSettlementInstallmentSucceededParams,
) (model.MerchantSettlementInstallment, error) {
	return MarkSucceeded(ctx, q.Tx, params)
}

func (q txQueryer) MarkFailed(
	ctx context.Context,
	params repo.MarkMerchantSettlementInstallmentFailedParams,
) (model.MerchantSettlementInstallment, error) {
	return MarkFailed(ctx, q.Tx, params)
}

func (q txQueryer) MarkCanceled(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	return MarkCanceled(ctx, q.Tx, id, updatedAt)
}

func (q txQueryer) AdjustAmount(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
	amountMinor uint64,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	return AdjustAmount(ctx, q.Tx, id, amountMinor, updatedAt)
}

func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.MerchantSettlementInstallmentID,
	status model.MerchantSettlementInstallmentStatus,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	return UpdateStatus(ctx, q.Tx, id, status, updatedAt)
}

func (q txQueryer) RecordPayoutStatus(ctx context.Context, params repo.RecordMerchantSettlementPayoutStatusParams) (model.MerchantSettlementInstallment, error) {
	return RecordPayoutStatus(ctx, q.Tx, params)
}
