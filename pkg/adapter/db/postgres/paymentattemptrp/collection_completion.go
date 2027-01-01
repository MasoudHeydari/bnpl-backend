package paymentattemptrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ListContractsWithBlockingAttempts preserves the single-contract eligibility
// predicate including unresolved terminal attempts and proven abandoned cases.
func (q txQueryer) ListContractsWithBlockingAttempts(ctx context.Context, ids []model.ContractID) ([]model.ContractID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const query = `SELECT DISTINCT contract_id FROM payment_attempts WHERE contract_id=ANY($1)` + blockingAttemptForContractPredicate
	type row struct {
		ID model.ContractID `db:"contract_id"`
	}
	rows, err := postgres.QueryAll[row](ctx, q.Tx, "list contracts with blocking attempts", query, ids,
		model.CreatedPaymentAttemptState, model.SubmittedPaymentAttemptState, model.ReconciliationRequiredPaymentAttemptState, model.ManualReviewRequiredPaymentAttemptState)
	if err != nil {
		return nil, err
	}
	out := make([]model.ContractID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out, nil
}
