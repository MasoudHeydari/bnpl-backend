package merchantreferenceversionrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repo is the stateless PostgreSQL version-floor repository.
type Repo struct{}

var _ repo.MerchantReferenceVersions = (*Repo)(nil)

// New constructs the repository.
func New() *Repo { return &Repo{} }

// Tx binds the repository to the caller's transaction.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantReferenceVersionTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type txQueryer struct{ *postgres.Tx }

const officialMerchantFloorSQL = `
SELECT NULLIF(reference_version, 0) AS reference_version
FROM merchant_reference_versions
WHERE aggregate_kind = 'merchant' AND aggregate_id = $1 AND merchant_id = $1`

// OfficialMerchantFloor uses only the official Merchant RPC counter.
func (q txQueryer) OfficialMerchantFloor(ctx context.Context, merchantID model.ExternalMerchantID) (*int64, error) {
	return q.readOfficialMerchantFloor(ctx, merchantID, officialMerchantFloorSQL)
}

// LockOfficialMerchantFloor serializes a commercial write with new official
// Merchant observations while leaving other shared readers unblocked.
func (q txQueryer) LockOfficialMerchantFloor(ctx context.Context, merchantID model.ExternalMerchantID) (*int64, error) {
	return q.readOfficialMerchantFloor(ctx, merchantID, officialMerchantFloorSQL+" FOR SHARE")
}

func (q txQueryer) readOfficialMerchantFloor(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	statement string,
) (*int64, error) {
	const op = "merchantreferenceversionrp.readOfficialMerchantFloor"

	type floorRow struct {
		Version *int64 `db:"reference_version"`
	}

	row, err := postgres.QueryOne[floorRow](ctx, q.Tx, op, statement, merchantID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("%s: read official merchant version: %w", op, err)
	}

	return row.Version, nil
}

// Observe locks one aggregate and preserves its newest reference and event evidence.
func (q txQueryer) Observe(ctx context.Context, observation repo.MerchantReferenceVersion) (int64, error) {
	const op = "merchantreferenceversionrp.Observe"
	if observation.MerchantID.IsZero() || observation.Version < 0 ||
		(!observation.Participation && observation.Version == 0) ||
		(observation.Participation && !observation.OutletID.IsZero()) ||
		(!observation.Participation && !observation.RequestID.IsZero()) ||
		(observation.EventFingerprint != "" && observation.ReferenceFingerprint != "") {
		return 0, fmt.Errorf("%s: invalid observation: %w", op, repo.ErrMerchantReferenceConflict)
	}

	kind, aggregateID := "merchant", observation.MerchantID.String()
	var requestID any
	if observation.Participation {
		kind = "participation"
		if !observation.RequestID.IsZero() {
			requestID = observation.RequestID
		}
	} else if !observation.OutletID.IsZero() {
		kind, aggregateID = "outlet", observation.OutletID.String()
	}

	// A separate row per aggregate allows independent counters. Even an equal
	// observation acquires the row lock, serializing admission with lifecycle writes.
	const statement = `
INSERT INTO merchant_reference_versions (
 aggregate_kind, aggregate_id, merchant_id, participation_request_id,
 version, event_version, event_fingerprint, reference_version, reference_fingerprint
)
VALUES ($1, $2, $3, $4, CASE WHEN $6 = '' THEN $5::bigint ELSE 0::bigint END,
 CASE WHEN $6 = '' THEN 0::bigint ELSE $5::bigint END, $6,
 CASE WHEN $7 = '' THEN 0::bigint ELSE $5::bigint END, $7)
ON CONFLICT (aggregate_kind, aggregate_id) DO UPDATE SET
 version = GREATEST(merchant_reference_versions.version, EXCLUDED.version),
 participation_request_id = COALESCE(merchant_reference_versions.participation_request_id, EXCLUDED.participation_request_id),
 event_version = GREATEST(merchant_reference_versions.event_version, EXCLUDED.event_version),
 event_fingerprint = CASE WHEN EXCLUDED.event_version > merchant_reference_versions.event_version
  THEN EXCLUDED.event_fingerprint ELSE merchant_reference_versions.event_fingerprint END,
 reference_version = GREATEST(merchant_reference_versions.reference_version, EXCLUDED.reference_version),
 reference_fingerprint = CASE WHEN EXCLUDED.reference_version > merchant_reference_versions.reference_version
  THEN EXCLUDED.reference_fingerprint ELSE merchant_reference_versions.reference_fingerprint END
WHERE merchant_reference_versions.merchant_id = EXCLUDED.merchant_id
 AND (merchant_reference_versions.participation_request_id IS NULL OR EXCLUDED.participation_request_id IS NULL
  OR merchant_reference_versions.participation_request_id = EXCLUDED.participation_request_id)
 AND (EXCLUDED.event_version = 0 OR EXCLUDED.event_version <> merchant_reference_versions.event_version
  OR EXCLUDED.event_fingerprint = merchant_reference_versions.event_fingerprint)
 AND (EXCLUDED.reference_version = 0 OR EXCLUDED.reference_version <> merchant_reference_versions.reference_version
  OR EXCLUDED.reference_fingerprint = merchant_reference_versions.reference_fingerprint)
RETURNING version`
	type versionRow struct {
		Version int64 `db:"version"`
	}
	row, err := postgres.QueryOne[versionRow](
		ctx,
		q.Tx,
		"observe merchant reference version",
		statement,
		kind,
		aggregateID,
		observation.MerchantID,
		requestID,
		observation.Version,
		observation.EventFingerprint,
		observation.ReferenceFingerprint,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return 0, fmt.Errorf("%s: inconsistent aggregate evidence: %w", op, repo.ErrMerchantReferenceConflict)
		}

		return 0, fmt.Errorf("%s: %w", op, err)
	}

	return row.Version, nil
}

// ClaimDueSync advances the durable schedule before any network call. A crashed
// worker leaves a bounded lease; concurrent workers claim distinct accounts.
func (q txQueryer) ClaimDueSync(ctx context.Context, now time.Time, leaseUntil time.Time) (model.ExternalMerchantID, error) {
	const op = "merchantreferenceversionrp.ClaimDueSync"
	const statement = `
WITH due AS (
 SELECT id FROM merchant_profiles WHERE reference_sync_after <= $1
 ORDER BY reference_sync_after, id LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE merchant_profiles p SET reference_sync_after = $2
FROM due WHERE p.id = due.id RETURNING p.external_merchant_id`
	type row struct {
		MerchantID model.ExternalMerchantID `db:"external_merchant_id"`
	}
	result, err := postgres.QueryOne[row](ctx, q.Tx, op, statement, now, leaseUntil)
	if err != nil {
		return model.ExternalMerchantID{}, fmt.Errorf("%s: %w", op, err)
	}
	return result.MerchantID, nil
}
