package installmentrp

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

// MarkCollectionPaid marks all authorized installments through the existing row
// triggers after financial evidence and charges were recorded in this transaction.
func (q txQueryer) MarkCollectionPaid(ctx context.Context, postings []repo.CollectionInstallmentPosting, paidAt, updatedAt time.Time) error {
	const op = "installmentrp.MarkCollectionPaid"
	ids := make([]model.InstallmentID, 0, len(postings))
	contracts := make([]model.ContractID, 0, len(postings))
	amounts := make([]int64, 0, len(postings))
	seen := make(map[model.InstallmentID]struct{}, len(postings))
	for _, p := range postings {
		if p.InstallmentID.IsZero() || p.ContractID.IsZero() || p.PaidAmountMinor == 0 || p.PaidAmountMinor > math.MaxInt64 {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid posted installment", op))
		}
		if _, ok := seen[p.InstallmentID]; ok {
			return cerr.Conflict(fmt.Errorf("%s: duplicate posted installment", op))
		}
		seen[p.InstallmentID] = struct{}{}
		ids = append(ids, p.InstallmentID)
		contracts = append(contracts, p.ContractID)
		amounts = append(amounts, int64(p.PaidAmountMinor))
	}
	const query = `UPDATE installments AS i SET status='paid', paid_amount_minor=p.amount, paid_at=$4, updated_at=$5
FROM unnest($1::uuid[],$2::uuid[],$3::bigint[]) AS p(installment_id,contract_id,amount)
WHERE i.id=p.installment_id AND i.contract_id=p.contract_id AND i.status IN ('scheduled','due','overdue')`
	affected, err := q.Tx.Exec(ctx, query, ids, contracts, amounts, paidAt, updatedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != int64(len(postings)) {
		return cerr.Conflict(fmt.Errorf("%s: posted installment set changed", op))
	}
	return nil
}

// ListByContractIDs returns each installment of the locked contracts.
func (q txQueryer) ListByContractIDs(ctx context.Context, ids []model.ContractID) ([]model.Installment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const query = `SELECT` + installmentColumns + ` FROM installments WHERE contract_id=ANY($1) ORDER BY contract_id,installment_order`
	return postgres.QueryAll[model.Installment](ctx, q.Tx, "list installments by contracts", query, ids)
}
