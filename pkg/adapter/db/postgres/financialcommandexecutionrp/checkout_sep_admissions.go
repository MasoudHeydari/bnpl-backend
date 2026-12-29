package financialcommandexecutionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListCheckoutSepAdmissionExecutions reads exact predecessor command history.
// The caller holds the checkout attempt lock for competing dispatch decisions;
// no journal lock may be taken after that domain row is locked.
func (r *Repo) ListCheckoutSepAdmissionExecutions(ctx context.Context, tx repo.Tx, predecessor model.PaymentAttemptID) ([]repo.FinancialCommandExecution, error) {
	const op = "financialcommandexecutionrp.Repo.ListCheckoutSepAdmissionExecutions"
	const query = `SELECT ` + executionColumns + `
FROM financial_command_executions
WHERE operation='checkout.sep_retry.admit' AND immutable_input->>'PredecessorID'=$1
ORDER BY created_at,command_id`
	return postgres.QueryAll[repo.FinancialCommandExecution](ctx, postgres.MustTx(tx), op, query, predecessor.String())
}
