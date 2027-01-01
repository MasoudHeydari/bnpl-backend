package merchantsettlementadjustmentrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repo binds refund and recovery queries to transaction scope.
type Repo struct{}

var _ repo.MerchantSettlementAdjustment = (*Repo)(nil)

// New returns a stateless merchant settlement adjustment repository.
func New() *Repo { return &Repo{} }

// Tx binds the adjustment and refund queries to the supplied transaction.
func (*Repo) Tx(tx repo.Tx) repo.MerchantSettlementAdjustmentTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type txQueryer struct{ *postgres.Tx }

const adjustmentColumns = `
 id, plan_id, contract_id, command_key,
 fingerprint, reason_code, external_merchant_id, merchant_entitlement_id,
 currency, original_gross_amount_minor, prior_gross_amount_minor, revised_gross_amount_minor,
 commission_rate_bps, revised_commission_amount_minor, revised_net_amount_minor, paid_amount_minor,
 recoverable_amount_minor, recovery_delta_amount_minor, manual_payable_amount_minor, financial_idempotency_key,
 state, next_attempt_at, created_at, updated_at,
 financial_adjustment_id, authoritative_result_ref,
 authoritative_occurred_at, dispatch_authorized_at, claim_generation`
const refundColumns = `
 event_id, refund_id, contract_id, revision,
 financial_refund_ref, external_merchant_id, currency, remaining_gross_amount_minor,
 reason_code, occurred_at, correlation_id, fingerprint,
 created_at, next_attempt_at, applied_at`

func (q txQueryer) InsertAdjustment(ctx context.Context, row model.MerchantSettlementAdjustment) (model.MerchantSettlementAdjustment, error) {
	const query = `INSERT INTO merchant_settlement_adjustments (
 plan_id, contract_id, command_key, fingerprint,
 reason_code, external_merchant_id, merchant_entitlement_id, currency,
 original_gross_amount_minor, prior_gross_amount_minor, revised_gross_amount_minor, commission_rate_bps,
 revised_commission_amount_minor, revised_net_amount_minor, paid_amount_minor, recoverable_amount_minor,
 recovery_delta_amount_minor, manual_payable_amount_minor, financial_idempotency_key, state,
 next_attempt_at, created_at, updated_at)
 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23) RETURNING ` + adjustmentColumns
	written, err := postgres.QueryOne[model.MerchantSettlementAdjustment](
		ctx,
		q.Tx,
		"insert settlement adjustment",
		query,
		row.PlanID,
		row.ContractID,
		row.CommandKey,
		row.Fingerprint,
		row.ReasonCode,
		row.ExternalMerchantID,
		row.MerchantEntitlementID,
		row.Currency,
		row.OriginalGrossAmountMinor,
		row.PriorGrossAmountMinor,
		row.RevisedGrossAmountMinor,
		row.CommissionRateBPS,
		row.RevisedCommissionAmountMinor,
		row.RevisedNetAmountMinor,
		row.PaidAmountMinor,
		row.RecoverableAmountMinor,
		row.RecoveryDeltaAmountMinor,
		row.ManualPayableAmountMinor,
		row.FinancialIdempotencyKey,
		row.State,
		row.NextAttemptAt,
		row.CreatedAt,
		row.UpdatedAt,
	)
	if postgres.IsUniqueViolation(err, "uq_merchant_settlement_adjustments_command") {
		return written, cerr.IdempotencyConflict(err)
	}

	return written, err
}

func (q txQueryer) FindAdjustment(ctx context.Context, commandKey string) (model.MerchantSettlementAdjustment, error) {
	const query = `SELECT ` + adjustmentColumns + ` FROM merchant_settlement_adjustments WHERE command_key=$1`
	return postgres.QueryOne[model.MerchantSettlementAdjustment](
		ctx,
		q.Tx,
		"find settlement adjustment",
		query,
		commandKey,
	)
}

func (q txQueryer) ClaimRecoveries(ctx context.Context, params repo.ClaimMerchantRecoveries) ([]model.MerchantSettlementAdjustment, error) {
	// Serialize first dispatch with cancellation's contract/plan locks.
	// Taking the contract row lock makes PostgreSQL recheck active state
	// if cancellation commits during candidate selection. Earlier claims
	// remain eligible for status lookup only, even after cancellation.
	const query = `WITH candidates AS (
 SELECT a.id
 FROM merchant_settlement_adjustments a
 JOIN merchant_settlement_plans p ON p.id=a.plan_id
 JOIN contracts c ON c.id=a.contract_id
 WHERE a.next_attempt_at <= $1
 AND (
  a.state IN ('accepted','unresolved')
  OR (a.state='pending' AND NOT $4::boolean AND c.status='active')
 )
 ORDER BY a.next_attempt_at, a.id LIMIT $3 FOR UPDATE OF c,p,a SKIP LOCKED
 ), claimed AS (
 UPDATE merchant_settlement_adjustments SET
 claim_generation=claim_generation+1, next_attempt_at=$2, updated_at=$1
 WHERE id IN (SELECT id FROM candidates) RETURNING *)
 SELECT ` + adjustmentColumns + ` FROM claimed`
	return postgres.QueryAll[model.MerchantSettlementAdjustment](
		ctx,
		q.Tx,
		"claim merchant recoveries",
		query,
		params.Now,
		params.LeaseUntil,
		params.Limit,
		params.ObserveOnly,
	)
}

// SuppressInvalidPendingRecoveries requires the caller's contract and plan lock.
// Pending means no durable dispatch authorization exists. Keep the immutable
// adjustment, but stop an instruction whose cumulative basis no longer holds.
func (q txQueryer) SuppressInvalidPendingRecoveries(ctx context.Context, id model.MerchantSettlementPlanID, now time.Time) error {
	const query = `UPDATE merchant_settlement_adjustments a
 SET state='manual_review',updated_at=GREATEST(a.updated_at,$2)
 FROM merchant_settlement_plans p JOIN contracts c ON c.id=p.contract_id
 WHERE a.plan_id=$1 AND p.id=a.plan_id AND a.state='pending' AND a.dispatch_authorized_at IS NULL
 AND (c.status IN ('canceling','canceled') OR EXISTS (
  SELECT 1 FROM merchant_settlement_installments i WHERE i.plan_id=p.id AND i.payout_status_conflict
 ) OR (
  SELECT COALESCE(SUM(x.recovery_delta_amount_minor) FILTER (WHERE x.state='pending'),0)
  FROM merchant_settlement_adjustments x WHERE x.plan_id=p.id
 ) > GREATEST(p.recoverable_amount_minor - (
  SELECT COALESCE(SUM(x.recovery_delta_amount_minor) FILTER (WHERE x.dispatch_authorized_at IS NOT NULL AND x.state<>'failed'),0)
  FROM merchant_settlement_adjustments x WHERE x.plan_id=p.id
 ),0))`
	_, err := q.Exec(ctx, query, id, now)
	return err
}

// AuthorizeRecoveryDispatch marks the last durable boundary before network I/O.
// After that boundary, even a crash before the actual RPC is possible dispatch.
func (q txQueryer) AuthorizeRecoveryDispatch(ctx context.Context, id model.MerchantSettlementAdjustmentID, generation int64, now time.Time) (bool, error) {
	const query = `UPDATE merchant_settlement_adjustments a SET state='unresolved',dispatch_authorized_at=$3,updated_at=GREATEST(a.updated_at,$3)
 FROM merchant_settlement_plans p JOIN contracts c ON c.id=p.contract_id
 WHERE a.id=$1 AND a.claim_generation=$2 AND a.next_attempt_at>$3 AND a.state='pending' AND a.dispatch_authorized_at IS NULL
 AND p.id=a.plan_id AND c.status='active'
 AND NOT EXISTS (SELECT 1 FROM merchant_settlement_installments i WHERE i.plan_id=p.id AND i.payout_status_conflict)
 AND (SELECT COALESCE(SUM(x.recovery_delta_amount_minor),0) FROM merchant_settlement_adjustments x
      WHERE x.plan_id=p.id AND (x.state='pending' OR (x.dispatch_authorized_at IS NOT NULL AND x.state<>'failed'))) <= p.recoverable_amount_minor`
	n, err := q.Exec(ctx, query, id, generation, now)
	return n == 1, err
}

func (q txQueryer) ResolveRecovery(ctx context.Context, params repo.ResolveMerchantRecovery) (bool, error) {
	const op = "merchantsettlementadjustmentrp.txQueryer.ResolveRecovery"
	const query = `UPDATE merchant_settlement_adjustments SET
 state=$3, financial_adjustment_id=COALESCE(financial_adjustment_id,$4::text),
 authoritative_result_ref=$5::text, authoritative_occurred_at=$6::timestamptz,
 next_attempt_at=$7::timestamptz, updated_at=$8::timestamptz
 WHERE id=$1 AND claim_generation=$2 AND next_attempt_at>$8::timestamptz
 AND state IN ('accepted','unresolved') AND dispatch_authorized_at IS NOT NULL
 AND ($4::text IS NULL OR financial_adjustment_id IS NULL OR financial_adjustment_id=$4::text)`
	result, err := q.Exec(
		ctx,
		query,
		params.ID,
		params.ClaimGeneration,
		params.State,
		params.FinancialAdjustmentID,
		params.AuthoritativeResultRef,
		params.AuthoritativeOccurredAt,
		params.NextAttemptAt,
		params.Now,
	)
	if err != nil {
		return false, fmt.Errorf("%s: resolve recovery: %w", op, err)
	}

	return result == 1, nil
}

func (q txQueryer) InsertRefund(ctx context.Context, row model.AuthoritativeMerchantRefund) (bool, error) {
	const op = "merchantsettlementadjustmentrp.txQueryer.InsertRefund"
	const query = `INSERT INTO merchant_settlement_refund_inbox (
 event_id, refund_id, contract_id, revision,
 financial_refund_ref, external_merchant_id, currency, remaining_gross_amount_minor,
 reason_code, occurred_at, correlation_id, fingerprint,
 created_at, next_attempt_at)
 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) ON CONFLICT DO NOTHING`
	result, err := q.Exec(
		ctx,
		query,
		row.EventID,
		row.RefundID,
		row.ContractID,
		row.Revision,
		row.FinancialRefundRef,
		row.ExternalMerchantID,
		row.Currency,
		row.RemainingGrossAmountMinor,
		row.ReasonCode,
		row.OccurredAt,
		row.CorrelationID,
		row.Fingerprint,
		row.CreatedAt,
		row.NextAttemptAt,
	)
	if err != nil {
		return false, fmt.Errorf("%s: enqueue refund: %w", op, err)
	}

	return result == 1, nil
}

func (q txQueryer) FindRefund(ctx context.Context, row model.AuthoritativeMerchantRefund) (model.AuthoritativeMerchantRefund, error) {
	const op = "merchantsettlementadjustmentrp.txQueryer.FindRefund"
	const query = `SELECT ` + refundColumns + ` FROM merchant_settlement_refund_inbox
 WHERE event_id=$1 OR refund_id=$2 OR (contract_id=$3 AND revision=$4) OR financial_refund_ref=$5
 ORDER BY event_id LIMIT 2`
	matching, err := postgres.QueryAll[model.AuthoritativeMerchantRefund](
		ctx,
		q.Tx,
		"find prior refund",
		query,
		row.EventID,
		row.RefundID,
		row.ContractID,
		row.Revision,
		row.FinancialRefundRef,
	)
	if err != nil {
		return model.AuthoritativeMerchantRefund{}, fmt.Errorf("%s: look up refund identities: %w", op, err)
	}

	if len(matching) != 1 {
		return model.AuthoritativeMerchantRefund{}, cerr.IdempotencyConflict(fmt.Errorf("%s: refund identities do not refer to a single event", op))
	}

	return matching[0], nil

}

func (q txQueryer) DueRefunds(ctx context.Context, now time.Time, limit int) ([]model.AuthoritativeMerchantRefund, error) {
	const query = `SELECT ` + refundColumns + ` FROM merchant_settlement_refund_inbox r
 WHERE r.applied_at IS NULL AND r.next_attempt_at <= $1 AND
 (r.revision=1 OR EXISTS (
  SELECT 1 FROM merchant_settlement_refund_inbox predecessor
  WHERE predecessor.contract_id=r.contract_id AND predecessor.revision=r.revision-1 AND predecessor.applied_at IS NOT NULL
 ))
 ORDER BY r.next_attempt_at, r.event_id LIMIT $2`
	return postgres.QueryAll[model.AuthoritativeMerchantRefund](
		ctx,
		q.Tx,
		"select due merchant refunds",
		query,
		now,
		limit,
	)
}

func (q txQueryer) LockRefund(ctx context.Context, eventID string) (model.AuthoritativeMerchantRefund, error) {
	const query = `SELECT ` + refundColumns + ` FROM merchant_settlement_refund_inbox WHERE event_id=$1 FOR UPDATE`
	return postgres.QueryOne[model.AuthoritativeMerchantRefund](ctx, q.Tx, "lock refund", query, eventID)
}

func (q txQueryer) MarkRefund(ctx context.Context, in repo.MarkMerchantRefund) error {
	const op = "merchantsettlementadjustmentrp.txQueryer.MarkRefund"
	const query = `UPDATE merchant_settlement_refund_inbox SET next_attempt_at=$2, applied_at=$3 WHERE event_id=$1 AND applied_at IS NULL`
	_, err := q.Exec(
		ctx,
		query,
		in.EventID,
		in.NextAttemptAt,
		in.AppliedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: update refund inbox state: %w", op, err)
	}

	return nil
}

func (q txQueryer) SummaryByPlanID(ctx context.Context, id model.MerchantSettlementPlanID) (model.MerchantSettlementAdjustmentSummary, error) {
	const op = "merchantsettlementadjustmentrp.txQueryer.SummaryByPlanID"
	const latestQuery = `SELECT ` + adjustmentColumns + ` FROM merchant_settlement_adjustments
 WHERE plan_id=$1 AND left(command_key,16) <> 'late_settlement:'
 ORDER BY revised_gross_amount_minor ASC, created_at DESC, id DESC LIMIT 1`
	latest, err := postgres.QueryOne[model.MerchantSettlementAdjustment](
		ctx,
		q.Tx,
		"find latest financial adjustment",
		latestQuery,
		id,
	)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantSettlementAdjustmentSummary{}, fmt.Errorf("%s: latest adjustment: %w", op, err)
	}

	hasLatest := err == nil
	const totalsQuery = `SELECT
 COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.dispatch_authorized_at IS NOT NULL),0)::bigint AS requested_amount_minor,
 COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.financial_adjustment_id IS NOT NULL AND a.state <> 'failed'),0)::bigint AS accepted_amount_minor,
 COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.state='succeeded'),0)::bigint AS succeeded_amount_minor,
 GREATEST(p.recoverable_amount_minor - COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.state='succeeded'),0),0)::bigint AS outstanding_amount_minor,
 COALESCE(BOOL_OR(a.dispatch_authorized_at IS NOT NULL AND a.state <> 'failed'),false) AS cancellation_requires_review,
 COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.state='pending'),0)::bigint AS pending_amount_minor,
 COALESCE(SUM(a.recovery_delta_amount_minor) FILTER (WHERE a.dispatch_authorized_at IS NOT NULL AND a.state<>'failed'),0)::bigint AS dispatched_exposure_amount_minor,
 COALESCE(BOOL_OR(a.state='manual_review'),false) AS needs_review
 FROM merchant_settlement_plans p
 LEFT JOIN merchant_settlement_adjustments a ON a.plan_id=p.id
 WHERE p.id=$1 GROUP BY p.id`
	// The generic strict row scanner does not accept a projection missing Latest.
	type totals struct {
		RequestedAmountMinor          uint64 `db:"requested_amount_minor"`
		AcceptedAmountMinor           uint64 `db:"accepted_amount_minor"`
		SucceededAmountMinor          uint64 `db:"succeeded_amount_minor"`
		OutstandingAmountMinor        uint64 `db:"outstanding_amount_minor"`
		CancellationRequiresReview    bool   `db:"cancellation_requires_review"`
		PendingAmountMinor            uint64 `db:"pending_amount_minor"`
		DispatchedExposureAmountMinor uint64 `db:"dispatched_exposure_amount_minor"`
		NeedsReview                   bool   `db:"needs_review"`
	}

	row, err := postgres.QueryOne[totals](ctx, q.Tx, "sum settlement recovery", totalsQuery, id)
	if err != nil {
		return model.MerchantSettlementAdjustmentSummary{}, fmt.Errorf("%s: sum recovery: %w", op, err)
	}

	summary := model.MerchantSettlementAdjustmentSummary{
		RequestedAmountMinor: row.RequestedAmountMinor, AcceptedAmountMinor: row.AcceptedAmountMinor,
		SucceededAmountMinor: row.SucceededAmountMinor, OutstandingAmountMinor: row.OutstandingAmountMinor,
		CancellationRequiresReview: row.CancellationRequiresReview,
		PendingAmountMinor:         row.PendingAmountMinor, DispatchedExposureAmountMinor: row.DispatchedExposureAmountMinor, NeedsReview: row.NeedsReview,
	}
	if hasLatest {
		summary.Latest = &latest
	}

	return summary, nil
}
