package merchantsettlementinstallmentrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RecordPayoutStatus appends one unique observation and any validated latest
// evidence under the caller's installment lock, independent of the historical
// succeeded/failed state. Only the current reconciliation generation schedules
// the next read. An older authoritative response may still supply evidence.
func RecordPayoutStatus[Q postgres.Queryer](ctx context.Context, q Q, params repo.RecordMerchantSettlementPayoutStatusParams) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.RecordPayoutStatus"
	const query = `UPDATE merchant_settlement_installments
SET payout_status_history = CASE WHEN payout_status_history @> jsonb_build_array($2::jsonb)
    THEN payout_status_history ELSE payout_status_history || jsonb_build_array($2::jsonb) END,
    payout_status_evidence = COALESCE($3::jsonb, payout_status_evidence),
    payout_status_conflict = payout_status_conflict OR $4::boolean,
    next_reconcile_at = CASE WHEN $5::boolean AND reconcile_attempt_count=$6::integer THEN $7::timestamptz ELSE next_reconcile_at END,
    updated_at = GREATEST(updated_at, $8::timestamptz)
WHERE id=$1 AND financial_settlement_allocation_id IS NOT NULL
AND status IN ('sent','succeeded','failed')
RETURNING` + installmentColumns
	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](ctx, q, "record settlement payout observation", query,
		params.ID, params.Entry, params.Evidence, params.Conflict, params.ScheduleNext, params.ReconcileGeneration, params.NextReconcileAt, params.UpdatedAt)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("%s: payout has no durable accepted allocation", op))
	}
	return row, err
}
