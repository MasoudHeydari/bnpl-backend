package checkoutsessionrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (q txQueryer) PreparePointCheckout(ctx context.Context, in repo.PointCheckoutPreparation) (model.PointCheckoutSource, error) {
	const op = "checkoutsessionrp.PreparePointCheckout"

	if in.PublishedActivationRevision < 0 ||
		(in.PublishedActivationRevision > 0 && (in.SourceLinkToken != "" || in.LinkID.IsZero())) {
		return model.PointCheckoutSource{}, cerr.InvalidArgument(fmt.Errorf("%s: explicit published link binding is required", op))
	}

	if in.SourceLinkToken != "" {
		if in.Scope != (model.MerchantPointPaymentLinkScope{}) || !in.LinkID.IsZero() {
			return model.PointCheckoutSource{}, cerr.InvalidArgument(fmt.Errorf("%s: ambiguous point link source", op))
		}

		binding, err := q.resolvePointPreparationLink(ctx, in.SourceLinkToken)
		if err != nil {
			return model.PointCheckoutSource{}, err
		}

		in.Scope = model.MerchantPointPaymentLinkScope{
			MerchantProfileID: binding.MerchantProfileID, ExternalMerchantID: binding.ExternalMerchantID,
			AcceptancePointID: binding.AcceptancePointID,
		}
		in.LinkID = binding.ID
	}

	profilesQ := merchantprofilerp.New().Tx(q.Tx)
	profile, err := profilesQ.LockByID(ctx, in.Scope.MerchantProfileID)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}

	if profile.ExternalMerchantID != in.Scope.ExternalMerchantID {
		return model.PointCheckoutSource{}, cerr.ResourceNotFound(fmt.Errorf("%s: merchant scope changed", op))
	}

	err = q.lockUsablePointLink(ctx, pointOfferSourceRow{
		MerchantProfileID:    in.Scope.MerchantProfileID,
		AcceptancePointID:    in.Scope.AcceptancePointID,
		PaymentLinkVersionID: in.LinkID,
	}, &in.PublishedActivationRevision)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}

	const read = `
SELECT id, customer_id, evaluation_generation, merchant_profile_id,
	merchant_acceptance_point_id, merchant_payment_link_id, requested_amount_minor,
	currency, point_purchase_description, expires_at > clock_timestamp() AS live
FROM checkout_sessions
WHERE merchant_profile_id = $1 AND idempotency_key = $2 AND merchant_acceptance_point_id IS NOT NULL`

	type priorPreparation struct {
		pointOfferSourceRow
		Amount      uint64         `db:"requested_amount_minor"`
		Currency    model.Currency `db:"currency"`
		Live        bool           `db:"live"`
		Description string         `db:"point_purchase_description"`
	}

	key := "point-preparation:" + in.CommandID.String()
	if in.PublishedActivationRevision > 0 {
		key = "point-publication-preparation:" + in.CommandID.String()
	}

	prior, err := postgres.QueryOne[priorPreparation](ctx,
		q.Tx,
		op,
		read,
		in.Scope.MerchantProfileID,
		key,
	)
	if err == nil {
		if prior.CustomerID != in.CustomerID || prior.AcceptancePointID != in.Scope.AcceptancePointID ||
			prior.PaymentLinkVersionID != in.LinkID || prior.Amount != in.AmountMinor || prior.Currency != in.Currency || prior.Description != in.Description {
			return model.PointCheckoutSource{}, cerr.IdempotencyConflict(fmt.Errorf("%s: preparation input changed", op))
		}

		if !prior.Live {
			return model.PointCheckoutSource{}, cerr.Conflict(fmt.Errorf("%s: preparation expired", op))
		}

		return prior.pointOfferSourceRow.asPointCheckoutSource(), nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PointCheckoutSource{}, err
	}

	const write = `
INSERT INTO checkout_sessions (
	merchant_profile_id, merchant_acceptance_point_id, merchant_payment_link_id, customer_id, origin,
	purchase_channel, merchant_order_id, idempotency_key, public_token, return_destination, return_url,
	requested_amount_minor, currency, point_purchase_description, status, expires_at, created_at, updated_at
) VALUES ($1,$2,$3,$4,'internal','payment_link',$5,$5,$6,'payment-link',$7,$8,$9,$13,CASE WHEN $12::bigint > 0 THEN 'open' ELSE 'unavailable' END,$10,$11,$11)
ON CONFLICT (merchant_profile_id, idempotency_key) DO NOTHING
RETURNING id, customer_id, evaluation_generation, merchant_profile_id, merchant_acceptance_point_id, merchant_payment_link_id`

	created, err := postgres.QueryOne[pointOfferSourceRow](
		ctx,
		q.Tx,
		op,
		write,
		in.Scope.MerchantProfileID,
		in.Scope.AcceptancePointID,
		in.LinkID,
		in.CustomerID,
		key,
		in.Token,
		in.ReturnURL,
		in.AmountMinor,
		in.Currency,
		in.ExpiresAt,
		in.Now,
		in.PublishedActivationRevision,
		in.Description,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.PointCheckoutSource{}, cerr.IdempotencyConflict(fmt.Errorf("%s: key already used by another checkout", op))
		}

		return model.PointCheckoutSource{}, err
	}

	return created.asPointCheckoutSource(), nil
}

type pointPreparationLinkRow struct {
	ID                 model.MerchantPaymentLinkID     `db:"id"`
	MerchantProfileID  model.MerchantProfileID         `db:"merchant_profile_id"`
	ExternalMerchantID model.ExternalMerchantID        `db:"external_merchant_id"`
	AcceptancePointID  model.MerchantAcceptancePointID `db:"merchant_acceptance_point_id"`
}

// Resolve identity first without taking the link lock. The shared writer then
// locks the merchant and rechecks the exact version under its lifecycle fence.
func (q txQueryer) resolvePointPreparationLink(ctx context.Context, token string) (pointPreparationLinkRow, error) {
	const statement = `
SELECT id, merchant_profile_id, external_merchant_id, merchant_acceptance_point_id
FROM merchant_payment_links
WHERE public_token=$1 AND merchant_acceptance_point_id IS NOT NULL AND point_activation_revision IS NULL
	AND merchant_outlet_id IS NULL AND external_outlet_id IS NULL
	AND purchase_channel='payment_link'`
	return postgres.QueryOne[pointPreparationLinkRow](ctx, q.Tx, "resolve internal point link", statement, token)
}
