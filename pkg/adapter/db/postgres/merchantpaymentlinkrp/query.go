package merchantpaymentlinkrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// These queries serve the Outlet flow. An Outlet workspace is not online-point authority.
const merchantPaymentLinkColumns = `
	id,
	merchant_profile_id,
	merchant_outlet_id,
	external_merchant_id,
	external_outlet_id,
	purchase_channel,
	public_token,
	root_link_id,
	previous_link_id,
	version,
	status,
	valid_from,
	valid_until,
	created_at,
	updated_at
`

const issuanceDeliveryColumns = `
	id,
	root_link_id,
	link_id,
	external_merchant_id,
	idempotency_key,
	request_fingerprint,
	expires_at,
	consumed_at,
	created_at
`

// GetByID returns a payment link version by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND id = $1`

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"get merchant payment link by id",
		query,
		id,
	)
}

// GetByPublicToken returns a payment link version by public token.
func GetByPublicToken[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	publicToken string,
) (model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND public_token = $1`

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"get merchant payment link by public token",
		query,
		publicToken,
	)
}

// GetActiveByRoot returns the active version of a logical link.
func GetActiveByRoot[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND root_link_id = $1 AND status = 'active'`

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"get active merchant payment link by root",
		query,
		rootID,
	)
}

// ListByMerchant returns the current (active or retiring) versions for a merchant.
// Empty slice is success.
func ListByMerchant[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) ([]model.MerchantPaymentLink, error) {
	if !scope.IsValid() {
		return []model.MerchantPaymentLink{}, nil
	}

	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND external_merchant_id = $1
	AND status IN ('active', 'retiring')
	AND ($2 OR external_outlet_id = ANY($3::uuid[]))
ORDER BY created_at DESC, version DESC`

	return postgres.QueryAll[model.MerchantPaymentLink](
		ctx,
		q,
		"list merchant payment links by merchant",
		query,
		merchantID,
		scope.IsAllOutlets(),
		scope.OutletIDs,
	)
}

// ListHistoryByRoot returns all versions of a logical link, newest first.
func ListHistoryByRoot[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND root_link_id = $1
ORDER BY version DESC`

	return postgres.QueryAll[model.MerchantPaymentLink](
		ctx,
		q,
		"list merchant payment link history by root",
		query,
		rootID,
	)
}

// LockByID locks a payment link version for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND id = $1
FOR UPDATE`

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"lock merchant payment link by id",
		query,
		id,
	)
}

// LockActiveByRoot locks the active version of a logical link.
func LockActiveByRoot[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND root_link_id = $1 AND status = 'active'
FOR UPDATE`

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"lock active merchant payment link by root",
		query,
		rootID,
	)
}

// lockRotationParents pre-acquires the same row locks required by FK checks on
// a new version. KEY SHARE lets separate roots sharing these parents proceed.
func lockRotationParents(
	ctx context.Context,
	q *postgres.Tx,
	link model.MerchantPaymentLink,
) error {
	const profileQuery = `SELECT id FROM merchant_profiles WHERE id = $1 FOR KEY SHARE`
	const outletQuery = `SELECT id FROM merchant_outlets WHERE id = $1 FOR KEY SHARE`

	type profileRow struct{ ID model.MerchantProfileID }
	type outletRow struct{ ID model.MerchantOutletID }

	_, err := postgres.QueryOne[profileRow](
		ctx,
		q,
		"lock payment link merchant parent",
		profileQuery,
		link.MerchantProfileID,
	)
	if err != nil {
		return err
	}

	_, err = postgres.QueryOne[outletRow](
		ctx,
		q,
		"lock payment link outlet parent",
		outletQuery,
		link.MerchantOutletID,
	)

	return err
}

// LockVersionsForRotation locks active and retiring versions of a root.
func LockVersionsForRotation[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLink, error) {
	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND root_link_id = $1
	AND status IN ('active', 'retiring')
ORDER BY version ASC
FOR UPDATE`

	return postgres.QueryAll[model.MerchantPaymentLink](
		ctx,
		q,
		"lock merchant payment link versions for rotation",
		query,
		rootID,
	)
}

// Create inserts a payment link version. Callers must supply a non-zero ID so
// version 1 can set root_link_id = id in the same insert.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	link model.MerchantPaymentLink,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkrp.Create"

	if link.ID.IsZero() {
		return model.MerchantPaymentLink{}, fmt.Errorf("%s: id is required", op)
	}

	const query = `
INSERT INTO merchant_payment_links (
	id,
	merchant_profile_id,
	merchant_outlet_id,
	external_merchant_id,
	external_outlet_id,
	purchase_channel,
	public_token,
	root_link_id,
	previous_link_id,
	version,
	status,
	valid_from,
	valid_until,
	created_at,
	updated_at
)
VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14
)
RETURNING` + merchantPaymentLinkColumns

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"create merchant payment link",
		query,
		link.ID,
		link.MerchantProfileID,
		link.MerchantOutletID,
		link.ExternalMerchantID,
		link.ExternalOutletID,
		link.PurchaseChannel,
		link.PublicToken,
		link.RootLinkID,
		link.PreviousLinkID,
		link.Version,
		link.Status,
		link.ValidFrom,
		link.ValidUntil,
		link.CreatedAt,
	)
}

// MarkRetiring moves an active version into retiring with a grace deadline.
func MarkRetiring[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
	validUntil time.Time,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	err := postgres.RequiredTime("validUntil", validUntil)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	err = postgres.RequiredTime("now", now)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	const query = `
UPDATE merchant_payment_links
SET status = 'retiring',
	valid_until = $2,
	updated_at = $3
WHERE merchant_acceptance_point_id IS NULL AND id = $1 AND status = 'active'
RETURNING` + merchantPaymentLinkColumns

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"mark merchant payment link retiring",
		query,
		id,
		validUntil.UTC(),
		now.UTC(),
	)
}

// MarkExpired moves a retiring version to expired.
func MarkExpired[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	err := postgres.RequiredTime("now", now)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	const query = `
UPDATE merchant_payment_links
SET status = 'expired',
	updated_at = $2
WHERE merchant_acceptance_point_id IS NULL AND id = $1 AND status = 'retiring'
RETURNING` + merchantPaymentLinkColumns

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"mark merchant payment link expired",
		query,
		id,
		now.UTC(),
	)
}

// MarkRevoked administratively invalidates a version.
func MarkRevoked[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	err := postgres.RequiredTime("now", now)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	const query = `
UPDATE merchant_payment_links
SET status = 'revoked',
	updated_at = $2
WHERE merchant_acceptance_point_id IS NULL AND id = $1 AND status IN ('active', 'retiring')
RETURNING` + merchantPaymentLinkColumns

	return postgres.QueryOne[model.MerchantPaymentLink](
		ctx,
		q,
		"mark merchant payment link revoked",
		query,
		id,
		now.UTC(),
	)
}

// ClaimDueRetiring locks and returns retiring versions whose grace has elapsed.
func ClaimDueRetiring[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	now time.Time,
	limit int,
) ([]model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkrp.ClaimDueRetiring"

	err := postgres.RequiredTime("now", now)
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		return nil, fmt.Errorf("%s: limit must be positive", op)
	}

	// Lock roots, not arbitrary version rows, and avoid blocking active
	// purchases or management commands. Read eligible rows in a new
	// statement after the fences are held to discard stale snapshots.
	const rootsQuery = `
SELECT r.id
FROM merchant_payment_links AS v
JOIN merchant_payment_links AS r ON r.id = v.root_link_id
WHERE v.merchant_acceptance_point_id IS NULL AND v.status = 'retiring' AND v.valid_until <= $1
ORDER BY v.valid_until, r.id
LIMIT $2
FOR UPDATE OF r SKIP LOCKED`

	type rootRow struct{ ID model.MerchantPaymentLinkID }

	roots, err := postgres.QueryAll[rootRow](
		ctx,
		q,
		"claim roots with due retiring payment links",
		rootsQuery,
		now.UTC(),
		limit,
	)
	if err != nil {
		return nil, err
	}

	if len(roots) == 0 {
		return []model.MerchantPaymentLink{}, nil
	}

	rootIDs := make([]model.MerchantPaymentLinkID, 0, len(roots))
	for _, root := range roots {
		rootIDs = append(rootIDs, root.ID)
	}

	const query = `SELECT` + merchantPaymentLinkColumns + `
FROM merchant_payment_links
WHERE merchant_acceptance_point_id IS NULL AND root_link_id = ANY($2::uuid[]) AND status = 'retiring' AND valid_until <= $1
ORDER BY valid_until, id
FOR UPDATE`

	return postgres.QueryAll[model.MerchantPaymentLink](
		ctx,
		q,
		"load retiring versions within payment link root fences",
		query,
		now.UTC(),
		rootIDs,
	)
}

// GetIssuanceDeliveryByRootIdempotencyKey loads a delivery for a root and key.
func GetIssuanceDeliveryByRootIdempotencyKey[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	rootID model.MerchantPaymentLinkID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	const query = `SELECT` + issuanceDeliveryColumns + `
FROM merchant_payment_link_issuance_deliveries
WHERE root_link_id = $1 AND idempotency_key = $2`

	return postgres.QueryOne[model.MerchantPaymentLinkIssuanceDelivery](
		ctx,
		q,
		"get payment link issuance delivery by root idempotency key",
		query,
		rootID,
		idempotencyKey,
	)
}

// GetIssuanceDeliveryByMerchantIdempotencyKey loads a delivery for a merchant and key.
func GetIssuanceDeliveryByMerchantIdempotencyKey[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	const query = `SELECT` + issuanceDeliveryColumns + `
FROM merchant_payment_link_issuance_deliveries
WHERE external_merchant_id = $1 AND idempotency_key = $2 AND idempotency_key LIKE 'create:%'`

	return postgres.QueryOne[model.MerchantPaymentLinkIssuanceDelivery](
		ctx,
		q,
		"get payment link issuance delivery by merchant idempotency key",
		query,
		merchantID,
		idempotencyKey,
	)
}

// CreateIssuanceDelivery stores an idempotency delivery row.
func CreateIssuanceDelivery[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	delivery model.MerchantPaymentLinkIssuanceDelivery,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	const query = `
INSERT INTO merchant_payment_link_issuance_deliveries (
	root_link_id,
	link_id,
	external_merchant_id,
	idempotency_key,
	request_fingerprint,
	expires_at,
	created_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING` + issuanceDeliveryColumns

	row, err := postgres.QueryOne[model.MerchantPaymentLinkIssuanceDelivery](
		ctx,
		q,
		"create payment link issuance delivery",
		query,
		delivery.RootLinkID,
		delivery.LinkID,
		delivery.ExternalMerchantID,
		delivery.IdempotencyKey,
		delivery.RequestFingerprint,
		delivery.ExpiresAt,
		delivery.CreatedAt,
	)
	if postgres.IsUniqueViolation(err, "uq_merchant_payment_link_issuance_deliveries_create_key") ||
		postgres.IsUniqueViolation(err, "uq_merchant_payment_link_issuance_deliveries_idempotency") {
		return model.MerchantPaymentLinkIssuanceDelivery{}, cerr.IdempotencyConflict(err)
	}

	return row, err
}

// MarkIssuanceDeliveryConsumed records the first token extraction time.
func MarkIssuanceDeliveryConsumed[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPaymentLinkIssuanceDeliveryID,
	consumedAt time.Time,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	err := postgres.RequiredTime("consumedAt", consumedAt)
	if err != nil {
		return model.MerchantPaymentLinkIssuanceDelivery{}, err
	}

	const query = `
UPDATE merchant_payment_link_issuance_deliveries
SET consumed_at = COALESCE(consumed_at, $2)
WHERE id = $1
RETURNING` + issuanceDeliveryColumns

	return postgres.QueryOne[model.MerchantPaymentLinkIssuanceDelivery](
		ctx,
		q,
		"mark payment link issuance delivery consumed",
		query,
		id,
		consumedAt.UTC(),
	)
}
