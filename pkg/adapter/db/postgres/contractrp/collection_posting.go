package contractrp

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReduceCollectionPrincipal decrements each already-locked contract by the
// sum of its authorized installments, retaining the active/underflow guards.
func (q txQueryer) ReduceCollectionPrincipal(ctx context.Context, postings []repo.CollectionInstallmentPosting, updatedAt time.Time) ([]model.Contract, error) {
	const op = "contractrp.ReduceCollectionPrincipal"
	ids := make([]model.ContractID, 0, len(postings))
	amounts := make([]int64, 0, len(postings))
	distinct := make(map[model.ContractID]struct{})
	for _, p := range postings {
		if p.PrincipalAmountMinor == 0 {
			continue
		}
		if p.ContractID.IsZero() || p.PrincipalAmountMinor > math.MaxInt64 {
			return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid principal", op))
		}
		ids = append(ids, p.ContractID)
		amounts = append(amounts, int64(p.PrincipalAmountMinor))
		distinct[p.ContractID] = struct{}{}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	// Unique inputs come from the complete locked installment projection.
	// Sum in SQL once, never infer principal from customer input.
	const query = `WITH totals AS (
 SELECT target_contract,SUM(amount)::bigint AS reduction
 FROM unnest($1::uuid[],$2::bigint[]) AS p(target_contract,amount) GROUP BY target_contract
) UPDATE contracts SET remaining_principal_amount_minor=remaining_principal_amount_minor-t.reduction, updated_at=$3
FROM totals t WHERE id=t.target_contract AND status='active' AND remaining_principal_amount_minor>=t.reduction
RETURNING` + contractColumns
	rows, err := postgres.QueryAll[model.Contract](ctx, q.Tx, op, query, ids, amounts, updatedAt)
	if err != nil {
		return nil, err
	}
	if len(rows) != len(distinct) {
		return nil, cerr.Conflict(fmt.Errorf("%s: contract remaining principal underflow or inactive", op))
	}
	return rows, nil
}

// MarkCollectionContractsCompleted performs the existing active-to-completed
// transition on the whole eligible set. Per-row triggers still execute.
func (q txQueryer) MarkCollectionContractsCompleted(ctx context.Context, ids []model.ContractID, completedAt, updatedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	const op = "contractrp.MarkCollectionContractsCompleted"
	const query = `UPDATE contracts SET status='completed',completed_at=$2,updated_at=$3 WHERE id=ANY($1) AND status='active' AND remaining_principal_amount_minor=0`
	affected, err := q.Tx.Exec(ctx, query, ids, completedAt, updatedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != int64(len(ids)) {
		return cerr.Conflict(fmt.Errorf("%s: contract completion set changed", op))
	}
	return nil
}
