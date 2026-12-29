package merchantpaymentlinkrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const managedPaymentLinkColumns = `
	id,
	merchant_profile_id,
	merchant_outlet_id,
	merchant_acceptance_point_id,
	point_activation_revision,
	point_plan_id,
	point_plan_version_id,
	external_merchant_id,
	external_outlet_id,
	purchase_channel,
	root_link_id,
	previous_link_id,
	version,
	status,
	valid_from,
	valid_until,
	created_at,
	updated_at
`

type managedPaymentLinkRow struct {
	ID                        model.MerchantPaymentLinkID      `db:"id"`
	MerchantProfileID         model.MerchantProfileID          `db:"merchant_profile_id"`
	MerchantOutletID          *model.MerchantOutletID          `db:"merchant_outlet_id"`
	MerchantAcceptancePointID *model.MerchantAcceptancePointID `db:"merchant_acceptance_point_id"`
	PointActivationRevision   *int64                           `db:"point_activation_revision"`
	PointPlanID               *model.FinancingPlanID           `db:"point_plan_id"`
	PointPlanVersionID        *model.FinancingPlanVersionID    `db:"point_plan_version_id"`
	ExternalMerchantID        model.ExternalMerchantID         `db:"external_merchant_id"`
	ExternalOutletID          *model.ExternalOutletID          `db:"external_outlet_id"`
	PurchaseChannel           model.PurchaseChannel            `db:"purchase_channel"`
	RootLinkID                model.MerchantPaymentLinkID      `db:"root_link_id"`
	PreviousLinkID            *model.MerchantPaymentLinkID     `db:"previous_link_id"`
	Version                   int64                            `db:"version"`
	Status                    model.MerchantPaymentLinkStatus  `db:"status"`
	ValidFrom                 time.Time                        `db:"valid_from"`
	ValidUntil                *time.Time                       `db:"valid_until"`
	CreatedAt                 time.Time                        `db:"created_at"`
	UpdatedAt                 time.Time                        `db:"updated_at"`
}

func (r managedPaymentLinkRow) managed() model.ManagedMerchantPaymentLink {
	var selection model.PointActivationPlanSelection
	if r.PointPlanID != nil && r.PointPlanVersionID != nil {
		selection = model.PointActivationPlanSelection{PlanID: *r.PointPlanID, PlanVersionID: *r.PointPlanVersionID}
	}

	return model.ManagedMerchantPaymentLink{
		ID: r.ID, RootLinkID: r.RootLinkID, PreviousLinkID: r.PreviousLinkID,
		MerchantProfileID: r.MerchantProfileID, MerchantOutletID: r.MerchantOutletID,
		MerchantAcceptancePointID: r.MerchantAcceptancePointID, PointActivationRevision: r.PointActivationRevision, PointPlan: selection,
		ExternalMerchantID: r.ExternalMerchantID, ExternalOutletID: r.ExternalOutletID,
		PurchaseChannel: r.PurchaseChannel, Version: r.Version, Status: r.Status,
		ValidFrom: r.ValidFrom, ValidUntil: r.ValidUntil, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

const managedPaymentLinkPredicate = `
(
	merchant_acceptance_point_id IS NULL
	OR (merchant_acceptance_point_id IS NOT NULL AND point_activation_revision IS NOT NULL)
)
`

// GetManagedByID returns an Outlet link or a published Point link.
func GetManagedByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
) (model.ManagedMerchantPaymentLink, error) {
	const query = `SELECT` + managedPaymentLinkColumns + `
FROM merchant_payment_links
WHERE id = $1 AND ` + managedPaymentLinkPredicate

	row, err := postgres.QueryOne[managedPaymentLinkRow](ctx, q, "get managed merchant payment link by id", query, id)
	if err != nil {
		return model.ManagedMerchantPaymentLink{}, err
	}

	return row.managed(), nil
}

// LockManagedByID locks an Outlet link or a published Point link for update.
func LockManagedByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
) (model.ManagedMerchantPaymentLink, error) {
	const query = `SELECT` + managedPaymentLinkColumns + `
FROM merchant_payment_links
WHERE id = $1 AND ` + managedPaymentLinkPredicate + `
FOR UPDATE`

	row, err := postgres.QueryOne[managedPaymentLinkRow](ctx, q, "lock managed merchant payment link by id", query, id)
	if err != nil {
		return model.ManagedMerchantPaymentLink{}, err
	}

	return row.managed(), nil
}

// ListManagedByMerchant returns current Outlet links in scope and, for
// all-outlet workspaces, published Point links. Prepared unpublished Point
// links stay hidden.
func ListManagedByMerchant[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	pointID *model.MerchantAcceptancePointID,
) ([]model.ManagedMerchantPaymentLink, error) {
	if !scope.IsValid() {
		return []model.ManagedMerchantPaymentLink{}, nil
	}

	const query = `SELECT` + managedPaymentLinkColumns + `
FROM merchant_payment_links
WHERE external_merchant_id = $1
	AND status IN ('active', 'retiring')
	AND (
		(
			merchant_acceptance_point_id IS NULL
			AND $4::uuid IS NULL
			AND ($2 OR external_outlet_id = ANY($3::uuid[]))
		)
		OR (
			$2
			AND merchant_acceptance_point_id IS NOT NULL
			AND point_activation_revision IS NOT NULL
			AND ($4::uuid IS NULL OR merchant_acceptance_point_id = $4)
		)
	)
ORDER BY created_at DESC, version DESC`

	rows, err := postgres.QueryAll[managedPaymentLinkRow](
		ctx,
		q,
		"list managed merchant payment links",
		query,
		merchantID,
		scope.IsAllOutlets(),
		scope.OutletIDs,
		pointID,
	)
	if err != nil {
		return nil, err
	}

	out := make([]model.ManagedMerchantPaymentLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.managed())
	}

	return out, nil
}

// ListManagedHistoryByRoot returns all managed versions of a logical link,
// newest first, including revoked and expired generations.
func ListManagedHistoryByRoot[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
) ([]model.ManagedMerchantPaymentLink, error) {
	const query = `SELECT` + managedPaymentLinkColumns + `
FROM merchant_payment_links
WHERE root_link_id = $1 AND ` + managedPaymentLinkPredicate + `
ORDER BY version DESC`

	rows, err := postgres.QueryAll[managedPaymentLinkRow](
		ctx,
		q,
		"list managed merchant payment link history",
		query,
		rootID,
	)
	if err != nil {
		return nil, err
	}

	out := make([]model.ManagedMerchantPaymentLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.managed())
	}

	return out, nil
}

// ClaimDuePointRetiring locks and returns published Point versions whose grace
// period has elapsed.
func ClaimDuePointRetiring[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	now time.Time,
	limit int,
) ([]model.ManagedMerchantPaymentLink, error) {
	const query = `SELECT` + managedPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NOT NULL
	AND point_activation_revision IS NOT NULL
	AND status = 'retiring'
	AND valid_until <= $1
ORDER BY valid_until, id
LIMIT $2
FOR UPDATE SKIP LOCKED`

	rows, err := postgres.QueryAll[managedPaymentLinkRow](
		ctx,
		q,
		"claim due retiring published point payment links",
		query,
		now.UTC(),
		limit,
	)
	if err != nil {
		return nil, err
	}

	out := make([]model.ManagedMerchantPaymentLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.managed())
	}

	return out, nil
}
