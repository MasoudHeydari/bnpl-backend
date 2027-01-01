package installmentchargerp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ListContractsWithUnpaidCustomerDebitCharges uses the same charge predicate
// as the existing single-contract completion check.
func (q txQueryer) ListContractsWithUnpaidCustomerDebitCharges(ctx context.Context, ids []model.ContractID) ([]model.ContractID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const query = `SELECT DISTINCT i.contract_id FROM installment_charges ic
    JOIN installments i ON i.id=ic.installment_id WHERE i.contract_id=ANY($1)` + unpaidCustomerDebitChargesByContract
	type row struct {
		ID model.ContractID `db:"contract_id"`
	}
	rows, err := postgres.QueryAll[row](ctx, q.Tx, "list contracts with unpaid debit charges", query, ids,
		model.CustomerInstallmentChargePayerType, model.DiscountInstallmentChargeType, model.WaiverInstallmentChargeType,
		model.OfferedInstallmentChargeStatus, model.AppliedInstallmentChargeStatus)
	if err != nil {
		return nil, err
	}
	out := make([]model.ContractID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out, nil
}
