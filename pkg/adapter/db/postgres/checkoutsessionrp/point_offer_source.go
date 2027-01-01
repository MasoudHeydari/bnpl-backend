package checkoutsessionrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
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
	AND origin = 'internal' AND purchase_channel = 'payment_link' AND status IN ('open', 'unavailable')
FOR UPDATE`

	stored, err := postgres.QueryOne[pointOfferSourceRow](
		ctx, q.Tx, op, query,
		expected.SessionID, expected.CustomerID, expected.EvaluationGeneration,
		expected.MerchantProfileID, expected.AcceptancePointID, expected.PaymentLinkVersionID,
	)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}

	// Point lifecycle appends take the same merchant fence. Read the
	// lifecycle after obtaining it, not from the statement that waited.
	merchantQ := merchantprofilerp.New().Tx(q.Tx)
	_, err = merchantQ.LockByID(ctx, stored.MerchantProfileID)
	if err != nil {
		return model.PointCheckoutSource{}, fmt.Errorf("%s: lock merchant lifecycle: %w", op, err)
	}

	err = q.lockUsablePointLink(ctx, stored, nil)
	if err != nil {
		return model.PointCheckoutSource{}, fmt.Errorf("%s: lock point link: %w", op, err)
	}

	const liveQuery = "SELECT id FROM checkout_sessions WHERE id = $1 AND expires_at > clock_timestamp()"
	type liveRow struct{ ID model.CheckoutSessionID }
	_, err = postgres.QueryOne[liveRow](
		ctx,
		q.Tx,
		op,
		liveQuery,
		stored.SessionID,
	)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}

	return stored.asPointCheckoutSource(), nil
}

func (r pointOfferSourceRow) asPointCheckoutSource() model.PointCheckoutSource {
	return model.PointCheckoutSource{
		SessionID: r.SessionID, CustomerID: r.CustomerID, EvaluationGeneration: r.EvaluationGeneration,
		MerchantProfileID: r.MerchantProfileID, AcceptancePointID: r.AcceptancePointID,
		PaymentLinkVersionID: r.PaymentLinkVersionID,
	}
}

func (q txQueryer) lockUsablePointLink(
	ctx context.Context,
	source pointOfferSourceRow,
	requiredPublicationRevision *int64,
) error {
	const op = "checkoutsessionrp.txQueryer.lockUsablePointLink"
	const query = `
SELECT l.id
FROM merchant_payment_links l
JOIN merchant_acceptance_points p ON p.id = l.merchant_acceptance_point_id
	AND p.merchant_profile_id = l.merchant_profile_id
LEFT JOIN LATERAL (
	SELECT e.to_status, e.revision FROM merchant_acceptance_point_lifecycle e
	WHERE e.acceptance_point_id = p.id ORDER BY e.revision DESC LIMIT 1
) lifecycle ON true
WHERE l.id = $1 AND p.id = $2 AND p.merchant_profile_id = $3
	AND NOT bnpl.merchant_point_channel_held(p.external_merchant_id,p.external_sales_channel_id)
	AND ($4::bigint IS NULL OR COALESCE(l.point_activation_revision, 0) = $4)
	AND (
		(l.point_activation_revision IS NULL AND COALESCE(lifecycle.to_status, p.status) = 'pending_readiness')
		OR (l.point_activation_revision = lifecycle.revision AND lifecycle.to_status = 'active'
            AND EXISTS (SELECT 1 FROM bnpl.point_live_plan_evidence(p.id,lifecycle.revision,clock_timestamp())))
	)
FOR UPDATE OF l`
	const usableQuery = `
SELECT id FROM merchant_payment_links
WHERE id = $1 AND valid_from <= clock_timestamp()
 AND (status = 'active' OR (status = 'retiring' AND valid_until > clock_timestamp()))`

	type linkRow struct {
		ID model.MerchantPaymentLinkID `db:"id"`
	}

	locked, err := postgres.QueryOne[linkRow](
		ctx, q.Tx, op, query, source.PaymentLinkVersionID, source.AcceptancePointID, source.MerchantProfileID, requiredPublicationRevision,
	)
	if err != nil {
		return err
	}

	// Sample the database clock after waiting for a competing version update.
	_, err = postgres.QueryOne[linkRow](ctx, q.Tx, op, usableQuery, locked.ID)
	return err
}

func (q txQueryer) ReadLockedPointCheckoutTerms(
	ctx context.Context,
	source model.PointCheckoutSource,
) (repo.PointCheckoutTerms, error) {
	const statement = `SELECT s.requested_amount_minor, s.currency, s.contract_id, s.public_token, s.return_url,
        COALESCE(l.point_activation_revision, 0) AS published_activation_revision
        FROM checkout_sessions s JOIN merchant_payment_links l ON l.id=s.merchant_payment_link_id
        WHERE s.id=$1 AND s.customer_id=$2 AND s.merchant_profile_id=$3 AND s.merchant_acceptance_point_id=$4
        AND s.merchant_payment_link_id=$5 AND s.evaluation_generation=$6 AND s.expires_at > clock_timestamp()`

	return postgres.QueryOne[repo.PointCheckoutTerms](
		ctx,
		q.Tx,
		"read exact locked point checkout terms",
		statement,
		source.SessionID,
		source.CustomerID,
		source.MerchantProfileID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
		source.EvaluationGeneration,
	)
}
