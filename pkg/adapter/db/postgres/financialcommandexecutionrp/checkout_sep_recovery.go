package financialcommandexecutionrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListRecoverableCheckoutSepExecutions selects outstanding local attachments
// and exact previously-dispatched ambiguous commands. No selection grants a
// lease or permits an undispatched operation to reach Financial Core.
func (r *Repo) ListRecoverableCheckoutSepExecutions(ctx context.Context, tx repo.Tx, now time.Time, limit, maxDispatches int) ([]repo.FinancialCommandExecution, error) {
	const op = "financialcommandexecutionrp.Repo.ListRecoverableCheckoutSepExecutions"
	const query = `SELECT ` + executionColumns + `
FROM financial_command_executions e
WHERE e.operation IN ('checkout.sep_retry.admit', 'checkout.sep_retry.replace')
  AND e.conflict_evidence IS NULL
  AND e.generation > 0
  AND (
      e.status = 'succeeded'
      OR (
          e.status IN ('dispatching', 'unresolved')
          AND e.generation < $3
          AND e.dispatch_tokens ? e.generation::text
          AND NOT COALESCE(e.evidence ? ('sep_dispatch_rejection_' || e.generation::text), false)
          AND (e.lease_until IS NULL OR e.lease_until <= $1)
      )
  )
  AND (
      (e.operation = 'checkout.sep_retry.admit' AND EXISTS (
          SELECT 1 FROM payment_attempts p
          WHERE p.id::text = e.immutable_input ->> 'PredecessorID'
            AND p.purpose = 'checkout_first_installment'
            AND p.closed_by_sep_admission_command_id IS NULL
            AND (e.status <> 'succeeded' OR (
                e.result ->> 'Status' = 'recorded_unconsumed'
                AND p.financial_positive_observed_at IS NULL
                AND p.financial_paid_at IS NULL
                AND p.applied_at IS NULL
                AND p.state <> 'succeeded'
            ))
      ))
      OR
      (e.operation = 'checkout.sep_retry.replace' AND EXISTS (
          SELECT 1 FROM payment_attempts p
          WHERE p.replacement_sep_admission_command_id::text = e.immutable_input ->> 'AdmissionCommandID'
            AND p.retry_of_attempt_id::text = e.immutable_input ->> 'PredecessorID'
            AND p.idempotency_key = e.immutable_input #>> '{Request,Checkout,IdempotencyKey}'
            AND p.purpose = 'checkout_first_installment'
            AND p.financial_payment_intent_id IS NULL
      ))
  )
ORDER BY e.updated_at, e.command_id
LIMIT $2`
	return postgres.QueryAll[repo.FinancialCommandExecution](ctx, postgres.MustTx(tx), op, query, now.UTC(), limit, maxDispatches)
}
