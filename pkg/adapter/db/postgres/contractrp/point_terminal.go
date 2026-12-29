package contractrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// confirmedPointTerminalUpfrontFailurePredicate identifies confirmed Point
// contracts whose checkout first-installment payment has a resolved unsuccessful
// Financial Core outcome and no remaining unresolved or successful attempt.
const confirmedPointTerminalUpfrontFailurePredicate = `
c.status = 'payment_pending'
AND c.point_checkout_session_id IS NOT NULL
AND EXISTS (
    SELECT 1 FROM point_checkout_financial_confirmations confirmation
    WHERE confirmation.contract_id = c.id
      AND confirmation.checkout_session_id = c.point_checkout_session_id
)
AND c.successful_financial_payment_attempt_id IS NULL
AND c.financial_merchant_entitlement_id IS NULL
AND c.financial_receivable_id IS NULL
AND EXISTS (
    SELECT 1 FROM payment_attempts p
    WHERE p.contract_id = c.id
      AND p.purpose = 'checkout_first_installment'
      AND p.state IN ('failed', 'canceled')
      AND p.financial_outcome_resolved
      AND p.financial_positive_observed_at IS NULL
      AND p.financial_paid_at IS NULL
      AND p.applied_at IS NULL
)
AND NOT EXISTS (
    SELECT 1 FROM payment_attempts p
    WHERE p.contract_id = c.id
      AND NOT (
          p.state IN ('failed', 'canceled')
          AND p.financial_outcome_resolved
          AND p.financial_positive_observed_at IS NULL
      AND p.financial_paid_at IS NULL
          AND p.applied_at IS NULL
      )
)`

// ListConfirmedPointTerminalUpfrontFailureContractIDs returns confirmed pending
// Point contracts whose checkout first-installment attempt is definitively
// unsuccessful and unresolved collection evidence is absent.
func ListConfirmedPointTerminalUpfrontFailureContractIDs[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	now time.Time,
	limit int,
) ([]model.ContractID, error) {
	const op = "contractrp.ListConfirmedPointTerminalUpfrontFailureContractIDs"

	if limit <= 0 {
		return nil, cerr.InvalidArgument(ErrInvalidClaimLimit, map[string]any{"limit": limit})
	}

	const query = `
SELECT c.id
FROM contracts c
WHERE ` + confirmedPointTerminalUpfrontFailurePredicate + `
AND EXISTS (SELECT 1 FROM checkout_sessions cs WHERE cs.id=c.point_checkout_session_id
    AND (cs.status='processing' OR (cs.status='open' AND LEAST(c.expires_at, COALESCE(c.financial_payment_expires_at, c.expires_at)) <= $2)))
ORDER BY c.updated_at ASC, c.id ASC
LIMIT $1`

	rows, err := q.Query(ctx, query, limit, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("%s: list confirmed point terminal upfront failures: %w", op, postgres.MapError(err))
	}

	defer rows.Close()

	idRows, err := postgres.ValuesInto[contractIDRow](postgres.MustRows(rows))
	if err != nil {
		return nil, fmt.Errorf("%s: list confirmed point terminal upfront failures: %w", op, err)
	}

	ids := make([]model.ContractID, len(idRows))
	for i := range idRows {
		ids[i] = idRows[i].ID
	}

	return ids, nil
}

func (q txQueryer) ListConfirmedPointTerminalUpfrontFailureContractIDs(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.ContractID, error) {
	return ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, q.Tx, now, limit)
}

// TouchPaymentPendingUpdatedAt moves a still-pending contract to the back of
// updated_at recovery order. Already-final contracts are left unchanged.
func TouchPaymentPendingUpdatedAt[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
	updatedAt time.Time,
) error {
	const op = "contractrp.TouchPaymentPendingUpdatedAt"

	if err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt}); err != nil {
		return err
	}

	const query = `
UPDATE contracts
SET updated_at = $2
WHERE id = $1
  AND status = $3`

	if _, err := q.Exec(ctx, query, contractID, updatedAt, model.PaymentPendingContractStatus); err != nil {
		return fmt.Errorf("%s: touch payment pending contract: %w", op, postgres.MapError(err))
	}

	return nil
}

func (q txQueryer) TouchPaymentPendingUpdatedAt(
	ctx context.Context,
	contractID model.ContractID,
	updatedAt time.Time,
) error {
	return TouchPaymentPendingUpdatedAt(ctx, q.Tx, contractID, updatedAt)
}
