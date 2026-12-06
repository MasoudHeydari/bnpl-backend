package merchantoutletrp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// merchantOutletColumns is the shared projection used by all read queries.
const merchantOutletColumns = `
	id,
	merchant_profile_id,
	external_merchant_id,
	external_outlet_id,
	display_name,
	status,
	commercial_status,
	presences,
 order_preparation_only,
	jurisdiction,
	offer_preparation_mode,
	aggregate_version,
	created_at,
	updated_at
`

// merchantOutletJoinColumns qualifies the shared projection for source-mapping joins.
const merchantOutletJoinColumns = `
	o.id,
	o.merchant_profile_id,
	o.external_merchant_id,
	o.external_outlet_id,
	o.display_name,
	o.status,
	o.commercial_status,
	o.presences,
 o.order_preparation_only,
	o.jurisdiction,
	o.offer_preparation_mode,
	o.aggregate_version,
	o.created_at,
	o.updated_at
`

// Create inserts a new outlet and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	externalMerchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	status model.OutletStatus,
	presences []model.OutletPresence,
	jurisdiction model.Jurisdiction,
	offerPreparationMode model.OfferPreparationMode,
	createdAt time.Time,
	updatedAt time.Time,
) (model.MerchantOutlet, error) {
	if err := postgres.RequiredTimes(map[string]time.Time{
		"created_at": createdAt,
		"updated_at": updatedAt,
	}); err != nil {
		return model.MerchantOutlet{}, err
	}

	if !offerPreparationMode.IsValid() {
		offerPreparationMode = model.DefaultOfferPreparationMode
	}

	const query = `
INSERT INTO merchant_outlets (
	merchant_profile_id,
	external_merchant_id,
	external_outlet_id,
	status,
	presences,
	jurisdiction,
	offer_preparation_mode,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING` + merchantOutletColumns

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"create merchant outlet",
		query,
		merchantProfileID,
		externalMerchantID,
		outletID,
		status,
		presences,
		jurisdiction,
		offerPreparationMode,
		createdAt,
		updatedAt,
	)
}

// UpdateOfferPreparationMode updates the trusted Offer preparation policy for an outlet.
func UpdateOfferPreparationMode[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantOutletID,
	mode model.OfferPreparationMode,
	updatedAt time.Time,
) (model.MerchantOutlet, error) {
	const op = "merchantoutletrp.UpdateOfferPreparationMode"

	if !mode.IsValid() {
		return model.MerchantOutlet{}, fmt.Errorf("%s: invalid offer preparation mode %q", op, mode)
	}

	if err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt}); err != nil {
		return model.MerchantOutlet{}, err
	}

	const query = `
UPDATE merchant_outlets
SET offer_preparation_mode = $2,
	updated_at = $3
WHERE id = $1
RETURNING` + merchantOutletColumns

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"update merchant outlet offer preparation mode",
		query,
		id,
		mode,
		updatedAt,
	)
}

// GetByID returns an outlet by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantOutletID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletColumns + `FROM merchant_outlets WHERE id = $1`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"get merchant outlet by id",
		query,
		id,
	)
}

// GetByOutletID returns an outlet by outlet identity id.
func GetByOutletID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletColumns + `FROM merchant_outlets WHERE external_outlet_id = $1`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"get merchant outlet by outlet id",
		query,
		outletID,
	)
}

// GetByPosGpsID returns the physical selling point addressed by a POS/GPS terminal.
func GetByPosGpsID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	posGpsID model.ExternalPosGpsID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletJoinColumns + `
FROM merchant_pos_terminals t
JOIN merchant_outlets o ON o.id = t.merchant_outlet_id
WHERE t.external_pos_gps_id = $1
  AND t.enabled = true
  AND o.presences @> '["PHYSICAL"]'::jsonb
`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"get merchant outlet by pos gps id",
		query,
		posGpsID,
	)
}

// ListByMerchantID returns all outlets configured for a merchant.
func ListByMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
) ([]model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletColumns + `FROM merchant_outlets WHERE external_merchant_id = $1 ORDER BY created_at ASC`
	const op = "merchantoutletrp.ListByMerchantID"

	rows, err := q.Query(ctx, query, merchantID)
	if err != nil {
		return nil, fmt.Errorf("%s: list merchant outlets: %w", op, postgres.MapError(err))
	}

	defer rows.Close()

	outlets, err := postgres.ValuesInto[model.MerchantOutlet](postgres.MustRows(rows))
	if err != nil {
		return nil, fmt.Errorf("%s: list merchant outlets: %w", op, err)
	}

	return outlets, nil
}

// ListByMerchantIDKeyset returns outlets for a merchant identity using
// keyset pagination ordered by created_at DESC, id DESC.
func ListByMerchantIDKeyset[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.KeysetRequest,
) ([]model.MerchantOutlet, error) {
	if !scope.IsValid() {
		return nil, cerr.Forbidden(nil)
	}

	outletIDs := make([]string, 0, len(scope.OutletIDs))
	for _, id := range scope.OutletIDs {
		outletIDs = append(outletIDs, id.String())
	}

	page.Order = pagination.OrderDesc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	args := []any{merchantID, scope.IsAllOutlets(), outletIDs}
	var conditions []string
	conditions = append(conditions, "external_merchant_id = $1")
	conditions = append(conditions, `($2 OR external_outlet_id = ANY($3::text[]::uuid[]))`)

	keysetWhere, keysetArgs, err := postgres.KeysetWhere("created_at", "id", page, len(args)+1)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	if keysetWhere != "" {
		conditions = append(conditions, keysetWhere)
		args = append(args, keysetArgs...)
	}

	limitSQL, limitArgs := postgres.Limit(page.Limit, len(args)+1)
	args = append(args, limitArgs...)

	query := `SELECT` + merchantOutletColumns + `
FROM merchant_outlets
WHERE ` + strings.Join(conditions, `
  AND `) + `
ORDER BY created_at DESC, id DESC
` + limitSQL

	return postgres.QueryAll[model.MerchantOutlet](
		ctx,
		q,
		"list merchant outlets by merchant id keyset",
		query,
		args...,
	)
}

// ListByMerchantIDOffset returns one page of outlets for a merchant
// identity using page/limit offset pagination.
func ListByMerchantIDOffset[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.OffsetRequest,
) ([]model.MerchantOutlet, error) {
	if !scope.IsValid() {
		return nil, cerr.Forbidden(nil)
	}

	outletIDs := make([]string, 0, len(scope.OutletIDs))
	for _, id := range scope.OutletIDs {
		outletIDs = append(outletIDs, id.String())
	}

	page.Order = pagination.OrderDesc
	page.Sort = pagination.DefaultSort
	page.Normalize()

	args := []any{merchantID, scope.IsAllOutlets(), outletIDs}
	limitOffsetSQL, limitOffsetArgs := postgres.LimitOffset(page, len(args)+1)
	args = append(args, limitOffsetArgs...)

	query := `SELECT` + merchantOutletColumns + `
FROM merchant_outlets
WHERE external_merchant_id = $1
  AND ($2 OR external_outlet_id = ANY($3::text[]::uuid[]))
ORDER BY created_at DESC, id DESC
` + limitOffsetSQL

	return postgres.QueryAll[model.MerchantOutlet](
		ctx,
		q,
		"list merchant outlets by merchant id offset",
		query,
		args...,
	)
}

// CountByMerchantID returns the number of outlets for a merchant identity.
func CountByMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) (int64, error) {
	if !scope.IsValid() {
		return 0, cerr.Forbidden(nil)
	}

	outletIDs := make([]string, 0, len(scope.OutletIDs))
	for _, id := range scope.OutletIDs {
		outletIDs = append(outletIDs, id.String())
	}

	const query = `
SELECT COUNT(*) AS count
FROM merchant_outlets
WHERE external_merchant_id = $1
  AND ($2 OR external_outlet_id = ANY($3::text[]::uuid[]))
`

	type countRow struct {
		Count int64 `db:"count"`
	}

	row, err := postgres.QueryOne[countRow](
		ctx,
		q,
		"count merchant outlets by merchant id",
		query,
		merchantID,
		scope.IsAllOutlets(),
		outletIDs,
	)
	if err != nil {
		return 0, err
	}

	return row.Count, nil
}

// LockByID returns an outlet by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantOutletID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletColumns + `FROM merchant_outlets WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"lock merchant outlet by id",
		query,
		id,
	)
}

// LockByOutletID returns an outlet by outletID and locks it for update.
func LockByOutletID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletColumns + `FROM merchant_outlets WHERE external_outlet_id = $1 FOR UPDATE`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"lock merchant outlet by outlet id",
		query,
		outletID,
	)
}

// LockByPosGpsID locks the physical outlet and POS mapping used for checkout resolution.
func LockByPosGpsID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	posGpsID model.ExternalPosGpsID,
) (model.MerchantOutlet, error) {
	const query = `SELECT` + merchantOutletJoinColumns + `
FROM merchant_pos_terminals t
JOIN merchant_outlets o ON o.id = t.merchant_outlet_id
WHERE t.external_pos_gps_id = $1
  AND t.enabled = true
  AND o.presences @> '["PHYSICAL"]'::jsonb
FOR UPDATE OF o, t
`

	return postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"lock merchant outlet by pos gps id",
		query,
		posGpsID,
	)
}

// UpsertReferenceProjection inserts or updates an outlet projection with version fencing.
func UpsertReferenceProjection[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	externalMerchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	displayName string,
	status model.OutletStatus,
	presences []model.OutletPresence,
	orderPreparationOnly bool,
	jurisdiction model.Jurisdiction,
	aggregateVersion int64,
	updatedAt time.Time,
) (bool, error) {
	const op = "merchantoutletrp.UpsertReferenceProjection"

	if aggregateVersion <= 0 {
		return false, fmt.Errorf("%s: aggregate version must be positive", op)
	}

	if err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt}); err != nil {
		return false, err
	}

	const query = `
INSERT INTO merchant_outlets (
	merchant_profile_id,
	external_merchant_id,
	external_outlet_id,
	display_name,
	status,
	presences,
 order_preparation_only,
	jurisdiction,
	offer_preparation_mode,
	aggregate_version,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
ON CONFLICT (external_outlet_id) DO UPDATE
SET
	display_name = EXCLUDED.display_name,
	status = EXCLUDED.status,
	presences = EXCLUDED.presences,
 order_preparation_only = EXCLUDED.order_preparation_only,
	aggregate_version = EXCLUDED.aggregate_version,
	updated_at = EXCLUDED.updated_at
WHERE merchant_outlets.aggregate_version < EXCLUDED.aggregate_version
  AND merchant_outlets.merchant_profile_id = EXCLUDED.merchant_profile_id
  AND merchant_outlets.external_merchant_id = EXCLUDED.external_merchant_id
RETURNING` + merchantOutletColumns

	_, err := postgres.QueryOne[model.MerchantOutlet](
		ctx,
		q,
		"upsert merchant outlet reference projection",
		query,
		merchantProfileID,
		externalMerchantID,
		outletID,
		displayName,
		status,
		presences,
		orderPreparationOnly,
		jurisdiction,
		model.DefaultOfferPreparationMode,
		aggregateVersion,
		updatedAt,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}
