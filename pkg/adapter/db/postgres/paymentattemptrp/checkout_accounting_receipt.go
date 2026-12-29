package paymentattemptrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BindCheckoutAccountingReceipt retains committed economic evidence before any
// local application. The caller holds the contract and target attempt locks.
func BindCheckoutAccountingReceipt[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.PaymentAttemptID,
	receiptID uuid.UUID,
	accountedAt, updatedAt time.Time,
) (model.PaymentAttempt, error) {
	const op = "paymentattemptrp.BindCheckoutAccountingReceipt"
	if id.IsZero() || receiptID == uuid.Nil || accountedAt.IsZero() || updatedAt.IsZero() {
		return model.PaymentAttempt{}, cerr.InvalidArgument(fmt.Errorf("%s: exact accounting identity and time required", op))
	}

	// Cross-debt races are additionally protected by the unique receipt index.
	// An existing receipt or successful attempt on another row must not be
	// displaced by a conflicting response.
	const query = `
UPDATE payment_attempts p
SET financial_accounting_receipt_id = $2,
    financial_accounted_at = $3,
    financial_paid_at = $3,
    updated_at = CASE WHEN p.financial_accounting_receipt_id IS NULL THEN $4 ELSE p.updated_at END
WHERE p.id = $1
  AND p.purpose = 'checkout_first_installment'
  AND p.financial_payment_intent_id IS NOT NULL
  AND p.financial_payment_attempt_id IS NOT NULL
  AND p.financial_collection_obligation_id IS NOT NULL
  AND (p.financial_accounting_receipt_id IS NULL OR p.financial_accounting_receipt_id = $2)
  AND (p.financial_accounted_at IS NULL OR p.financial_accounted_at = $3)
  AND (p.financial_paid_at IS NULL OR p.financial_paid_at = $3)
  AND NOT EXISTS (
      SELECT 1 FROM payment_attempts other
      WHERE other.id <> p.id AND (
          other.financial_accounting_receipt_id = $2
          OR (other.installment_id = p.installment_id
              AND (other.financial_accounting_receipt_id IS NOT NULL OR other.state = 'succeeded'))
      )
  )
RETURNING` + paymentAttemptColumnsP

	row, err := postgres.QueryOne[model.PaymentAttempt](ctx, q, op, query, id, receiptID, accountedAt.UTC(), updatedAt.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: primary accounting evidence conflicts with stored debt", op))
	}

	return row, err
}

// RecordCheckoutPositiveEvidence saves an observation timestamp, not the
// provider's debit time or receipt. Both the original and replacement remain
// independently unresolved until authoritative accounting/terminal evidence.
func RecordCheckoutPositiveEvidence[Q postgres.Queryer](ctx context.Context, q Q, id model.PaymentAttemptID, observedAt time.Time) error {
	const op = "paymentattemptrp.RecordCheckoutPositiveEvidence"
	if id.IsZero() || observedAt.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: attempt and observation time required", op))
	}
	const query = `
UPDATE payment_attempts
SET financial_positive_observed_at = COALESCE(financial_positive_observed_at, $2),
    updated_at = CASE WHEN financial_positive_observed_at IS NULL THEN GREATEST(updated_at, $2) ELSE updated_at END
WHERE id = $1 AND purpose = 'checkout_first_installment' AND financial_payment_intent_id IS NOT NULL
`
	count, err := q.Exec(ctx, query, id, observedAt.UTC())
	if err != nil {
		return postgres.MapError(err)
	}
	if count != 1 {
		return cerr.Conflict(fmt.Errorf("%s: exact checkout attempt required", op))
	}
	return nil
}

// HasCheckoutPositiveEvidence projects the positive fence for every exact
// attempt of this checkout debt. Receipt-first application also closes action.
func HasCheckoutPositiveEvidence[Q postgres.Queryer](ctx context.Context, q Q, id model.PaymentAttemptID) (bool, error) {
	const op = "paymentattemptrp.HasCheckoutPositiveEvidence"
	const query = `
SELECT EXISTS (
    SELECT 1 FROM payment_attempts selected
    JOIN payment_attempts history ON history.contract_id = selected.contract_id
        AND history.installment_id = selected.installment_id AND history.purpose = selected.purpose
    WHERE selected.id = $1 AND selected.purpose = 'checkout_first_installment'
        AND (history.financial_positive_observed_at IS NOT NULL OR history.financial_accounting_receipt_id IS NOT NULL)
) AS present
`
	type row struct {
		Present bool `db:"present"`
	}
	value, err := postgres.QueryOne[row](ctx, q, op, query, id)
	return value.Present, err
}
