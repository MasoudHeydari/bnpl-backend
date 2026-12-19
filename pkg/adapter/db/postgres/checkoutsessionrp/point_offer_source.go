package checkoutsessionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.CheckoutSessionPointTxQueryer = txQueryer{}

// pointOfferSourceRow deliberately projects only immutable or fenced fields.
type pointOfferSourceRow struct {
	SessionID            model.CheckoutSessionID         `db:"id"`
	CustomerID           model.CustomerID                `db:"customer_id"`
	EvaluationGeneration int64                           `db:"evaluation_generation"`
	MerchantProfileID    model.MerchantProfileID         `db:"merchant_profile_id"`
	AcceptancePointID    model.MerchantAcceptancePointID `db:"merchant_acceptance_point_id"`
	PaymentLinkVersionID model.MerchantPaymentLinkID     `db:"merchant_payment_link_id"`
}

func (q txQueryer) LockPointOfferSource(
	ctx context.Context,
	expected model.PointCheckoutSource,
) (model.PointCheckoutSource, error) {
	const op = "checkoutsessionrp.txQueryer.LockPointOfferSource"
	const query = `
SELECT id, customer_id, evaluation_generation, merchant_profile_id, merchant_acceptance_point_id, merchant_payment_link_id
FROM checkout_sessions
WHERE id = $1 AND customer_id = $2 AND evaluation_generation = $3
	AND merchant_profile_id = $4 AND merchant_acceptance_point_id = $5 AND merchant_payment_link_id = $6
	AND origin = 'internal' AND purchase_channel = 'payment_link' AND status = 'unavailable'
FOR UPDATE`

	stored, err := postgres.QueryOne[pointOfferSourceRow](
		ctx, q.Tx, op, query,
		expected.SessionID, expected.CustomerID, expected.EvaluationGeneration,
		expected.MerchantProfileID, expected.AcceptancePointID, expected.PaymentLinkVersionID,
	)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}

	return model.PointCheckoutSource{
		SessionID: stored.SessionID, CustomerID: stored.CustomerID, EvaluationGeneration: stored.EvaluationGeneration,
		MerchantProfileID: stored.MerchantProfileID, AcceptancePointID: stored.AcceptancePointID,
		PaymentLinkVersionID: stored.PaymentLinkVersionID,
	}, nil
}
