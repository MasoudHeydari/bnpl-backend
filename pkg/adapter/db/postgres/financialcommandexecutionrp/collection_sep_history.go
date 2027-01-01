package financialcommandexecutionrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListCollectionSepExecutions reads batch-scoped admissions and replacements.
// The caller must not lock a journal row while holding the batch lock.
func (r *Repo) ListCollectionSepExecutions(ctx context.Context, tx repo.Tx, batchID uuid.UUID) ([]repo.FinancialCommandExecution, error) {
	const query = `SELECT ` + executionColumns + `
FROM financial_command_executions
WHERE operation IN ('collection.sep_retry.admit','collection.sep_retry.replace')
  AND immutable_input->>'BatchID'=$1
ORDER BY created_at,command_id`
	return postgres.QueryAll[repo.FinancialCommandExecution](ctx, postgres.MustTx(tx), "list collection SEP commands", query, batchID.String())
}

// ListRecoverableCollectionSepExecutions is independent of the current batch
// lifecycle: late historical command receipts may resolve after accounting.
func (r *Repo) ListRecoverableCollectionSepExecutions(ctx context.Context, tx repo.Tx, now time.Time, limit, maxDispatches int) ([]repo.FinancialCommandExecution, error) {
	const query = `SELECT ` + executionColumns + `
FROM financial_command_executions
WHERE operation IN ('collection.sep_retry.admit','collection.sep_retry.replace')
  AND conflict_evidence IS NULL
  AND status IN ('dispatching','unresolved')
  AND generation > 0 AND generation < $3
  AND dispatch_tokens ? generation::text
  AND NOT COALESCE(evidence ? ('collection_sep_dispatch_rejection_' || generation::text), false)
  AND (lease_until IS NULL OR lease_until <= $1)
ORDER BY updated_at,command_id LIMIT $2`
	return postgres.QueryAll[repo.FinancialCommandExecution](ctx, postgres.MustTx(tx), "list recoverable collection SEP commands", query, now.UTC(), limit, maxDispatches)
}
