package merchantpresencerp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const merchantPresenceColumns = `
	id,
	merchant_profile_id,
	merchant_outlet_id,
	external_merchant_id,
	external_outlet_id,
	external_presence_id,
	kind,
	status,
	display_name,
	aggregate_version,
	created_at,
	updated_at
`

// GetByExternalPresenceID returns a presence projection by Merchant presence id.
func GetByExternalPresenceID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	const query = `SELECT` + merchantPresenceColumns + `
FROM merchant_presences
WHERE external_presence_id = $1`

	return postgres.QueryOne[model.MerchantPresence](
		ctx,
		q,
		"get merchant presence by external presence id",
		query,
		presenceID,
	)
}

// GetByID returns a presence projection by internal id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPresenceID,
) (model.MerchantPresence, error) {
	const query = `SELECT` + merchantPresenceColumns + `
FROM merchant_presences
WHERE id = $1`

	return postgres.QueryOne[model.MerchantPresence](
		ctx,
		q,
		"get merchant presence by id",
		query,
		id,
	)
}

// LockByExternalPresenceID locks a presence projection for update.
func LockByExternalPresenceID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	const query = `SELECT` + merchantPresenceColumns + `
FROM merchant_presences
WHERE external_presence_id = $1
FOR UPDATE`

	return postgres.QueryOne[model.MerchantPresence](
		ctx,
		q,
		"lock merchant presence by external presence id",
		query,
		presenceID,
	)
}

// UpsertProjection inserts or refreshes a presence when the incoming version is
// newer. An equal or older version returns the durable row unchanged.
func UpsertProjection[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	presence model.MerchantPresence,
	now time.Time,
) (model.MerchantPresence, error) {
	const op = "merchantpresencerp.UpsertProjection"

	err := postgres.RequiredTime("now", now)
	if err != nil {
		return model.MerchantPresence{}, fmt.Errorf("%s: %w", op, err)
	}

	const query = `
INSERT INTO merchant_presences (
	merchant_profile_id,
	merchant_outlet_id,
	external_merchant_id,
	external_outlet_id,
	external_presence_id,
	kind,
	status,
	display_name,
	aggregate_version,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
ON CONFLICT (external_presence_id) DO UPDATE
SET
	kind = EXCLUDED.kind,
	status = EXCLUDED.status,
	display_name = EXCLUDED.display_name,
	aggregate_version = EXCLUDED.aggregate_version,
	updated_at = EXCLUDED.updated_at
WHERE merchant_presences.aggregate_version < EXCLUDED.aggregate_version
	AND merchant_presences.merchant_profile_id = EXCLUDED.merchant_profile_id
	AND merchant_presences.merchant_outlet_id = EXCLUDED.merchant_outlet_id
	AND merchant_presences.external_merchant_id = EXCLUDED.external_merchant_id
	AND merchant_presences.external_outlet_id = EXCLUDED.external_outlet_id
RETURNING` + merchantPresenceColumns

	row, err := postgres.QueryOne[model.MerchantPresence](
		ctx,
		q,
		"upsert merchant presence projection",
		query,
		presence.MerchantProfileID,
		presence.MerchantOutletID,
		presence.ExternalMerchantID,
		presence.ExternalOutletID,
		presence.ExternalPresenceID,
		presence.Kind,
		presence.Status,
		presence.DisplayName,
		presence.AggregateVersion,
		now.UTC(),
	)
	if err == nil {
		return row, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantPresence{}, err
	}

	// The conflict update was skipped for a stale version or different owner.
	existing, loadErr := GetByExternalPresenceID(ctx, q, presence.ExternalPresenceID)
	if loadErr != nil {
		return model.MerchantPresence{}, fmt.Errorf("%s: %w", op, err)
	}

	return existing, nil
}
