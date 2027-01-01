package checkoutsessionrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.PointCheckoutRetryTxQueryer = txQueryer{}

// LockPointRetrySource checks the exact published Point source under the same
// merchant/link fence as origination. The caller has already locked the
// contract and its attempts; the contract's payment deadline governs retry.
func (q txQueryer) LockPointRetrySource(ctx context.Context, claim model.PointCheckoutFinancialConfirmation, allowProcessing bool) error {
	const op = "checkoutsessionrp.txQueryer.LockPointRetrySource"
	const query = `SELECT id, customer_id, evaluation_generation, merchant_profile_id, merchant_acceptance_point_id, merchant_payment_link_id
FROM checkout_sessions
WHERE id=$1 AND customer_id=$2 AND evaluation_generation=$3 AND merchant_profile_id=$4
 AND merchant_acceptance_point_id=$5 AND merchant_payment_link_id=$6 AND contract_id=$7 AND decision_id=$8
 AND origin='internal' AND purchase_channel='payment_link' AND (status='open' OR ($9 AND status='processing'))
FOR UPDATE`
	source := claim.Source
	stored, err := postgres.QueryOne[pointOfferSourceRow](ctx, q.Tx, op, query,
		source.SessionID, source.CustomerID, source.EvaluationGeneration, source.MerchantProfileID,
		source.AcceptancePointID, source.PaymentLinkVersionID, claim.ContractID, claim.DecisionID, allowProcessing)
	if err != nil {
		return err
	}

	merchantQ := merchantprofilerp.New().Tx(q.Tx)
	if _, err = merchantQ.LockByID(ctx, stored.MerchantProfileID); err != nil {
		return fmt.Errorf("%s: lock merchant lifecycle: %w", op, err)
	}

	return q.lockUsablePointLink(ctx, stored, &claim.ActivationRevision)
}
