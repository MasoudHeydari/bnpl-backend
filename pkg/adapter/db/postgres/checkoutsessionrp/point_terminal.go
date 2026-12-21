package checkoutsessionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type publishedPointCheckoutLockRow struct {
	pointOfferSourceRow
	ContractID model.ContractID `db:"contract_id"`
	DecisionID model.DecisionID `db:"decision_id"`
}

func (q txQueryer) LockPublishedPointCheckoutByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (repo.PointCheckoutSourceLock, error) {
	const op = "checkoutsessionrp.txQueryer.LockPublishedPointCheckoutByContractID"
	const statement = `
SELECT id, customer_id, evaluation_generation, merchant_profile_id,
       merchant_acceptance_point_id, merchant_payment_link_id, contract_id, decision_id
FROM checkout_sessions
WHERE merchant_acceptance_point_id IS NOT NULL AND contract_id = $1
  AND origin = 'internal' AND purchase_channel = 'payment_link'
FOR UPDATE`

	row, err := postgres.QueryOne[publishedPointCheckoutLockRow](ctx, q.Tx, op, statement, contractID)
	if err != nil {
		return repo.PointCheckoutSourceLock{}, err
	}

	return repo.PointCheckoutSourceLock{
		Source:     row.asPointCheckoutSource(),
		ContractID: row.ContractID,
		DecisionID: row.DecisionID,
	}, nil
}

func (q txQueryer) ReadPointFinancialConfirmationByContract(
	ctx context.Context,
	contractID model.ContractID,
) (model.PointCheckoutFinancialConfirmation, error) {
	const op = "checkoutsessionrp.txQueryer.ReadPointFinancialConfirmationByContract"
	const statement = `SELECT ` + pointFinancialConfirmationColumns + `
FROM point_checkout_financial_confirmations
WHERE contract_id = $1`

	row, err := postgres.QueryOne[pointFinancialConfirmationRow](ctx, q.Tx, op, statement, contractID)
	if err != nil {
		return model.PointCheckoutFinancialConfirmation{}, err
	}

	return row.asClaim(), nil
}
