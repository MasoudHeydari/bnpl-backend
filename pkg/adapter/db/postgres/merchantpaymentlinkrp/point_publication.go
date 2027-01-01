package merchantpaymentlinkrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type publishedPointLinkRow struct {
	ID                 model.MerchantPaymentLinkID     `db:"id"`
	RootLinkID         model.MerchantPaymentLinkID     `db:"root_link_id"`
	Version            int64                           `db:"version"`
	Status             model.MerchantPaymentLinkStatus `db:"status"`
	ValidFrom          time.Time                       `db:"valid_from"`
	ValidUntil         *time.Time                      `db:"valid_until"`
	ProfileID          model.MerchantProfileID         `db:"merchant_profile_id"`
	ExternalMerchantID model.ExternalMerchantID        `db:"external_merchant_id"`
	PointID            model.MerchantAcceptancePointID `db:"merchant_acceptance_point_id"`
	ActivationRevision int64                           `db:"point_activation_revision"`
	HasAvailablePlans  bool                            `db:"has_available_plans"`
}

const publishedPointLinkColumns = `id, root_link_id, version, status, valid_from, valid_until,
	merchant_profile_id, external_merchant_id, merchant_acceptance_point_id, point_activation_revision`

func (r publishedPointLinkRow) publication() model.PublishedMerchantPointPaymentLink {
	return model.PublishedMerchantPointPaymentLink{
		Scope: model.MerchantPointPaymentLinkScope{
			MerchantProfileID:  r.ProfileID,
			ExternalMerchantID: r.ExternalMerchantID,
			AcceptancePointID:  r.PointID,
		},
		Link: model.MerchantPointPaymentLink{
			ID: r.ID, RootLinkID: r.RootLinkID, Version: r.Version,
			Status: r.Status, ValidUntil: r.ValidUntil,
		},
		ActivationRevision: r.ActivationRevision,
		ValidFrom:          r.ValidFrom,
	}
}

// CreatePublishedPointRoot creates a new outlet-free root for an exact currently
// active revision. It never uses, updates or converts an existing prepared link.
func (*Repo) CreatePublishedPointRoot(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	id model.MerchantPaymentLinkID,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.CreatePublishedPointRoot"
	const statement = `
INSERT INTO merchant_payment_links (
	id, root_link_id, version, merchant_profile_id, external_merchant_id,
	merchant_acceptance_point_id, point_activation_revision, public_token,
	status, valid_from, created_at, updated_at
) VALUES ($1, $1, 1, $2, $3, $4, $5, $6, 'active', $7, $7, $7)
RETURNING ` + publishedPointLinkColumns + `, true AS has_available_plans`

	row, err := postgres.QueryOne[publishedPointLinkRow](
		ctx,
		postgres.MustTx(tx),
		op,
		statement,
		id,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		revision,
		token,
		now.UTC(),
	)
	if err != nil {
		return model.PublishedMerchantPointPaymentLink{}, err
	}

	return row.publication(), nil
}

// CreatePublishedPointSuccessor inserts the next published version for the same
// Point and activation revision. It never rebinds the destination or Point.
func (*Repo) CreatePublishedPointSuccessor(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	previous model.PublishedMerchantPointPaymentLink,
	id model.MerchantPaymentLinkID,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.CreatePublishedPointSuccessor"
	const statement = `
INSERT INTO merchant_payment_links (
	id, root_link_id, previous_link_id, version, merchant_profile_id, external_merchant_id,
	merchant_acceptance_point_id, point_activation_revision, public_token,
	status, valid_from, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'active', $10, $10, $10)
RETURNING ` + publishedPointLinkColumns + `, true AS has_available_plans`

	row, err := postgres.QueryOne[publishedPointLinkRow](
		ctx,
		postgres.MustTx(tx),
		op,
		statement,
		id,
		previous.Link.RootLinkID,
		previous.Link.ID,
		previous.Link.Version+1,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		revision,
		token,
		now.UTC(),
	)
	if err != nil {
		return model.PublishedMerchantPointPaymentLink{}, err
	}

	return row.publication(), nil
}

// GetPublishedPointLinkByToken reads an eligible publication without exposing
// the token. Legacy outlet links and prepared Point links never resolve here.
func (*Repo) GetPublishedPointLinkByToken(
	ctx context.Context,
	conn repo.Conn,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	return getPublishedPointLinkByToken(ctx, postgres.MustConn(conn), token, now)
}

// GetPublishedPointLinkByTokenTx rechecks the publication in the caller's
// transaction. Commerce commands hold the merchant profile lock first.
func (*Repo) GetPublishedPointLinkByTokenTx(
	ctx context.Context,
	tx repo.Tx,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	return getPublishedPointLinkByToken(ctx, postgres.MustTx(tx), token, now)
}

// ReadPublishedPointTokenForDelivery returns the opaque token only for the
// exact scoped live publication named by an authenticated issuance receipt.
func (*Repo) ReadPublishedPointTokenForDelivery(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	linkID model.MerchantPaymentLinkID,
	now time.Time,
) (string, error) {
	const op = "merchantpaymentlinkrp.ReadPublishedPointTokenForDelivery"
	const statement = `
SELECT l.public_token
FROM merchant_payment_links l
CROSS JOIN (SELECT $6::timestamptz AS at) observed
WHERE l.merchant_profile_id = $1 AND l.external_merchant_id = $2
	AND l.merchant_acceptance_point_id = $3 AND l.point_activation_revision = $4 AND l.id = $5
	AND ` + usablePointPublication + ` AND l.valid_from <= $6
	AND (l.status = 'active' OR (l.status = 'retiring' AND l.valid_until > $6))`

	type tokenRow struct {
		Token string `db:"public_token"`
	}

	row, err := postgres.QueryOne[tokenRow](
		ctx,
		postgres.MustTx(tx),
		op,
		statement,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		revision,
		linkID,
		now.UTC(),
	)
	if err != nil {
		return "", err
	}

	return row.Token, nil
}

const usablePointPublication = `l.point_activation_revision IS NOT NULL AND EXISTS (
	SELECT 1 FROM bnpl.point_live_plan_evidence(l.merchant_acceptance_point_id, l.point_activation_revision, observed.at)
)`

// Point security/lifecycle is separate from temporary plan availability.
const currentPointPublication = `l.point_activation_revision IS NOT NULL AND EXISTS (
    SELECT 1 FROM merchant_acceptance_points p
    JOIN merchant_profiles m ON m.id=p.merchant_profile_id AND m.external_merchant_id=p.external_merchant_id
    JOIN LATERAL (
        SELECT e.revision,e.to_status FROM merchant_acceptance_point_lifecycle e
        WHERE e.acceptance_point_id=p.id ORDER BY e.revision DESC LIMIT 1
    ) latest ON latest.to_status='active' AND latest.revision=l.point_activation_revision
    WHERE p.id=l.merchant_acceptance_point_id AND p.merchant_profile_id=l.merchant_profile_id
      AND p.external_merchant_id=l.external_merchant_id AND p.sales_channel_status='active'
      AND m.status IN ('active','pending_review') AND m.commercial_status IN ('','ACTIVE')
)`

func getPublishedPointLinkByToken[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.GetPublishedPointLinkByToken"
	const statement = `
SELECT ` + publishedPointLinkColumns + `, (` + usablePointPublication + `) AS has_available_plans
FROM merchant_payment_links l
CROSS JOIN (SELECT $2::timestamptz AS at) observed
WHERE l.public_token = $1 AND ` + currentPointPublication + ` AND l.valid_from <= $2
	AND (l.status = 'active' OR (l.status = 'retiring' AND l.valid_until > $2))`

	row, err := postgres.QueryOne[publishedPointLinkRow](
		ctx,
		q,
		op,
		statement,
		token,
		now.UTC(),
	)
	if err != nil {
		return model.PublishedMerchantPointPaymentLink{}, err
	}

	if !row.HasAvailablePlans {
		return model.PublishedMerchantPointPaymentLink{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	return row.publication(), nil
}
