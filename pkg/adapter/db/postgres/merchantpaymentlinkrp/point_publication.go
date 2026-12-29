package merchantpaymentlinkrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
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
	PlanID             model.FinancingPlanID           `db:"point_plan_id"`
	PlanVersionID      model.FinancingPlanVersionID    `db:"point_plan_version_id"`
}

const publishedPointLinkColumns = `id, root_link_id, version, status, valid_from, valid_until,
	merchant_profile_id, external_merchant_id, merchant_acceptance_point_id, point_activation_revision, point_plan_id, point_plan_version_id`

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
		Plan:               model.PointActivationPlanSelection{PlanID: r.PlanID, PlanVersionID: r.PlanVersionID},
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
	plan model.PointActivationPlanSelection,
	id model.MerchantPaymentLinkID,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.CreatePublishedPointRoot"
	const statement = `
INSERT INTO merchant_payment_links (
	id, root_link_id, version, merchant_profile_id, external_merchant_id,
	merchant_acceptance_point_id, point_activation_revision, point_plan_id, point_plan_version_id, public_token,
	status, valid_from, created_at, updated_at
) VALUES ($1, $1, 1, $2, $3, $4, $5, $6, $7, $8, 'active', $9, $9, $9)
RETURNING ` + publishedPointLinkColumns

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
		plan.PlanID,
		plan.PlanVersionID,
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
	merchant_acceptance_point_id, point_activation_revision, point_plan_id, point_plan_version_id, public_token,
	status, valid_from, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'active', $12, $12, $12)
RETURNING ` + publishedPointLinkColumns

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
		previous.Plan.PlanID,
		previous.Plan.PlanVersionID,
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
	SELECT 1
	FROM (
		SELECT e.revision, e.to_status, e.activation_evidence
		FROM merchant_acceptance_point_lifecycle e
		WHERE e.acceptance_point_id = l.merchant_acceptance_point_id AND e.merchant_profile_id = l.merchant_profile_id
		ORDER BY e.revision DESC LIMIT 1
	) latest
	CROSS JOIN LATERAL jsonb_array_elements(latest.activation_evidence->'plans') AS proof
	JOIN financing_plan_versions v ON v.id=l.point_plan_version_id AND v.plan_id=l.point_plan_id
	JOIN financing_plans fp ON fp.id=v.plan_id AND fp.status='active' AND fp.current_version=v.version
	JOIN agreements annex ON annex.id::text=proof #>> '{annex,ID}'
		AND annex.acceptance_point_id=l.merchant_acceptance_point_id AND annex.merchant_profile_id=l.merchant_profile_id
		AND annex.status='active' AND annex.superseded_at IS NULL
		AND annex.governing_since <= observed.at AND (annex.valid_from IS NULL OR annex.valid_from <= observed.at)
		AND (annex.valid_to IS NULL OR annex.valid_to > observed.at)
	JOIN agreements master ON master.id=annex.master_agreement_id AND master.merchant_profile_id=l.merchant_profile_id
		AND master.id::text = latest.activation_evidence #>> '{master,ID}'
		AND master.status='active' AND master.superseded_at IS NULL
		AND master.governing_since <= observed.at AND (master.valid_from IS NULL OR master.valid_from <= observed.at)
		AND (master.valid_to IS NULL OR master.valid_to > observed.at)
	JOIN LATERAL (
		SELECT h.revision,h.status FROM merchant_point_eligibility_history h
		WHERE h.acceptance_point_id=l.merchant_acceptance_point_id AND h.merchant_profile_id=l.merchant_profile_id
		  AND h.financing_plan_id=fp.id AND h.financing_plan_version_id=v.id AND h.channel='payment_link'
		ORDER BY h.revision DESC LIMIT 1
	) current_grant ON current_grant.status='approved' AND current_grant.revision::text=proof->>'approval_revision'
	WHERE latest.to_status = 'active' AND latest.revision = l.point_activation_revision
	  AND proof->>'plan_id'=l.point_plan_id::text AND proof->>'plan_version_id'=l.point_plan_version_id::text
	  AND NOT bnpl.point_plan_blocked(l.merchant_acceptance_point_id, l.point_plan_id)
	  AND v.published_at <= observed.at
)`

func getPublishedPointLinkByToken[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.GetPublishedPointLinkByToken"
	const statement = `
SELECT ` + publishedPointLinkColumns + `
FROM merchant_payment_links l
CROSS JOIN (SELECT $2::timestamptz AS at) observed
WHERE l.public_token = $1 AND ` + usablePointPublication + ` AND l.valid_from <= $2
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

	return row.publication(), nil
}
