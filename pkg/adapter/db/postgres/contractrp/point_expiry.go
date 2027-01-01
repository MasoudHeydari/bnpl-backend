package contractrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// pointPreConfirmationExpiryPredicate is applied before the expiry batch
// LIMIT, and again under lock. A durable claim or ambiguous external effect
// cannot be aged out by this job. A clean created attempt is local preparation
// only; any dispatch count or lease is evidence that it might not be local.
const pointPreConfirmationExpiryPredicate = `
(
    c.point_checkout_session_id IS NULL
    OR (
        NOT EXISTS (
            SELECT 1 FROM point_checkout_financial_confirmations confirmation
            WHERE confirmation.contract_id = c.id
        )
        AND num_nonnulls(
            c.payment_reference, c.payment_id, c.financial_invoice_id, c.financial_merchant_entitlement_id,
            c.financial_receivable_id, c.financial_collection_obligation_id, c.financial_payment_intent_id,
            c.financial_payment_attempt_id, c.successful_financial_payment_attempt_id, c.financial_payment_session_id,
            c.financial_payment_link, c.financial_payment_expires_at
        ) = 0
        AND NOT c.financial_payment_reused_idempotent_result
        AND NOT EXISTS (
            SELECT 1 FROM payment_attempts p
            WHERE p.contract_id = c.id
              AND NOT (
                  p.purpose = 'checkout_first_installment'
                  AND (
                      (
                          p.state = 'created' AND NOT p.financial_outcome_resolved
                          AND p.financial_session_create_attempt_count = 0
                          AND p.reconciliation_attempt_count = 0
                          AND num_nonnulls(
                              p.financial_session_create_lease_until, p.financial_session_create_lease_token,
                              p.submitted_at, p.financial_positive_observed_at, p.financial_accounting_receipt_id,
                              p.financial_paid_at, p.applied_at, p.financial_collection_obligation_id,
                              p.financial_payment_intent_id, p.financial_payment_attempt_id, p.financial_payment_session_id,
                              p.financial_payment_expires_at, p.payment_url, p.reconciliation_reason,
                              p.reconciliation_requested_at, p.next_reconciliation_at, p.reconciliation_resolved_at,
                              p.last_reconciliation_error, p.manual_review_required_at, p.failed_at, p.canceled_at, p.expired_at
                          ) = 0
                      )
                      OR (p.state IN ('failed', 'canceled') AND p.financial_outcome_resolved
                          AND p.financial_positive_observed_at IS NULL AND p.financial_paid_at IS NULL AND p.applied_at IS NULL)
                  )
              )
        )
        AND (
            SELECT count(*) FROM payment_attempts p
            WHERE p.contract_id = c.id AND p.purpose = 'checkout_first_installment' AND p.state = 'created'
        ) <= 1
    )
)`

// CanExpireUnconfirmedPointContract rechecks the exact predicate while holding
// all attempt rows. The caller must already hold the contract row lock: claim
// insertion and new attempts cannot pass that lock until expiry commits.
func (q txQueryer) CanExpireUnconfirmedPointContract(ctx context.Context, id model.ContractID) (bool, error) {
	const op = "contractrp.CanExpireUnconfirmedPointContract"
	const lockAttempts = `
SELECT id FROM payment_attempts
WHERE contract_id = $1
ORDER BY id
FOR UPDATE`

	type attemptRow struct {
		ID model.PaymentAttemptID `db:"id"`
	}

	_, err := postgres.QueryAll[attemptRow](ctx, q.Tx, op, lockAttempts, id)
	if err != nil {
		return false, err
	}

	// Use a fresh statement after locks so a committed reservation or claim
	// observed while waiting is not lost to the previous statement snapshot.
	const statement = `SELECT ` + pointPreConfirmationExpiryPredicate + ` AS eligible
FROM contracts c
WHERE c.id = $1 AND c.status = 'payment_pending' AND c.point_checkout_session_id IS NOT NULL`

	type eligibilityRow struct {
		Eligible bool `db:"eligible"`
	}

	row, err := postgres.QueryOne[eligibilityRow](ctx, q.Tx, op, statement, id)
	if err != nil {
		return false, err
	}

	return row.Eligible, nil
}
