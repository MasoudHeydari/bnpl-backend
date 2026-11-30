package merchantparticipationrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const merchantParticipationColumns = `
 r.request_id,
 r.application_id,
 r.external_merchant_id,
 CASE WHEN d.progress_status = 'READY' THEN e.merchant_profile_id ELSE NULL END AS merchant_profile_id,
 d.progress_event_id::text AS progress_event_id,
 d.owner_version,
 e.declaration_revision,
 e.policy_id,
 e.policy_version,
 d.progress_status,
 e.issues,
 d.delivery_status,
 d.attempt_count,
 d.lock_version,
 d.next_attempt_at
`

// Get returns the newest durably evaluated revision of a request.
func Get[Q postgres.Queryer](ctx context.Context, q Q, id model.MerchantParticipationRequestID) (model.MerchantParticipation, error) {
	const query = `SELECT` + merchantParticipationColumns + `
FROM merchant_participation_requests r
JOIN merchant_participation_evaluations e ON e.request_id = r.request_id
JOIN merchant_participation_progress_deliveries d
  ON d.request_id = e.request_id AND d.declaration_revision = e.declaration_revision
WHERE r.request_id = $1
ORDER BY d.owner_version DESC
LIMIT 1
`

	return postgres.QueryOne[model.MerchantParticipation](
		ctx,
		q,
		"merchantparticipationrp.Get",
		query,
		id,
	)
}

// Insert stores the evaluation and its ordered progress reports atomically.
// provisioningEventID is required for a successful evaluation, which queues
// PROVISIONING before READY. A rejected declaration has only one report.
func Insert(
	ctx context.Context,
	q *postgres.Tx,
	p model.MerchantParticipation,
	provisioningEventID string,
	now time.Time,
) error {
	const op = "merchantparticipationrp.Insert"

	const identityQuery = `
INSERT INTO merchant_participation_requests (request_id, application_id, external_merchant_id, created_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (request_id) DO NOTHING
`
	_, err := q.Exec(
		ctx,
		identityQuery,
		p.RequestID,
		p.ApplicationID,
		p.MerchantID,
		now,
	)
	if err != nil {
		return fmt.Errorf("%s: insert identity: %w", op, postgres.MapError(err))
	}

	const evaluationQuery = `
INSERT INTO merchant_participation_evaluations (
 request_id, declaration_revision, external_merchant_id, merchant_profile_id,
 policy_id, policy_version, progress_status, issues, created_at
)
SELECT request_id, $4, external_merchant_id, $5, $6, $7, $8, $9, $10
FROM merchant_participation_requests
WHERE request_id = $1 AND application_id = $2 AND external_merchant_id = $3
`
	result, err := q.Exec(
		ctx,
		evaluationQuery,
		p.RequestID,
		p.ApplicationID,
		p.MerchantID,
		p.DeclarationRevision,
		p.ProfileID,
		p.PolicyID,
		p.PolicyVersion,
		p.ProgressStatus,
		p.Issues,
		now,
	)
	if err != nil {
		return fmt.Errorf("%s: insert evaluation: %w", op, postgres.MapError(err))
	}

	if result != 1 {
		return fmt.Errorf("%s: immutable participation identity differs", op)
	}

	const deliveryQuery = `
INSERT INTO merchant_participation_progress_deliveries (
 progress_event_id, request_id, declaration_revision, owner_version, progress_status,
 delivery_status, attempt_count, next_attempt_at, created_at, updated_at
)
VALUES ($1::text::uuid, $2, $3, $4, $5, 'pending', 0, $6, $6, $6)
`
	if p.ProgressStatus == model.MerchantParticipationReady {
		_, err = q.Exec(
			ctx,
			deliveryQuery,
			provisioningEventID,
			p.RequestID,
			p.DeclarationRevision,
			p.OwnerVersion-1,
			model.MerchantParticipationProvisioning,
			now,
		)
		if err != nil {
			return fmt.Errorf("%s: insert provisioning delivery: %w", op, postgres.MapError(err))
		}
	}

	_, err = q.Exec(
		ctx,
		deliveryQuery,
		p.EventID,
		p.RequestID,
		p.DeclarationRevision,
		p.OwnerVersion,
		p.ProgressStatus,
		now,
	)
	if err != nil {
		return fmt.Errorf("%s: insert progress delivery: %w", op, postgres.MapError(err))
	}

	return nil
}

// ClaimDue reserves one due delivery; a crashed worker's lease expires automatically.
func ClaimDue(ctx context.Context, q *postgres.Tx, now, leaseUntil time.Time) (model.MerchantParticipation, error) {
	const query = `
WITH candidate AS (
 SELECT progress_event_id
 FROM merchant_participation_progress_deliveries d
 WHERE d.delivery_status = 'pending'
   AND d.next_attempt_at <= $1
   AND NOT EXISTS (
       SELECT 1
       FROM merchant_participation_progress_deliveries preceding
       WHERE preceding.request_id = d.request_id
         AND preceding.owner_version < d.owner_version
         AND preceding.delivery_status NOT IN ('delivered', 'superseded')
   )
 ORDER BY d.next_attempt_at, d.request_id, d.owner_version
 LIMIT 1
 FOR UPDATE SKIP LOCKED
), claimed AS (
 UPDATE merchant_participation_progress_deliveries p
 SET attempt_count = p.attempt_count + 1,
     lock_version = p.lock_version + 1,
     next_attempt_at = $2,
     updated_at = $1
 WHERE p.progress_event_id = (SELECT progress_event_id FROM candidate)
 RETURNING p.*
)
SELECT` + merchantParticipationColumns + `
FROM claimed d
JOIN merchant_participation_requests r ON r.request_id = d.request_id
JOIN merchant_participation_evaluations e
  ON e.request_id = d.request_id AND e.declaration_revision = d.declaration_revision
`

	return postgres.QueryOne[model.MerchantParticipation](
		ctx,
		q,
		"merchantparticipationrp.ClaimDue",
		query,
		now,
		leaseUntil,
	)
}

// SupersedeIncomplete retires a revision-zero report that Merchant can no
// longer accept after the initial declaration was completed. The immutable
// report and its owner version remain in history. A later version must not
// be sent until every earlier report is delivered or conclusively superseded.
func SupersedeIncomplete(
	ctx context.Context,
	q *postgres.Tx,
	id model.MerchantParticipationRequestID,
	ownerVersion int64,
	now time.Time,
) error {
	const op = "merchantparticipationrp.SupersedeIncomplete"

	const query = `
UPDATE merchant_participation_progress_deliveries
SET delivery_status = 'superseded',
    last_error = 'declaration_completed_before_delivery',
    updated_at = $3
WHERE request_id = $1
  AND owner_version = $2
  AND declaration_revision = 0
  AND progress_status = 'CHANGES_REQUESTED'
  AND delivery_status IN ('pending', 'blocked', 'superseded')
`
	updated, err := q.Exec(
		ctx,
		query,
		id,
		ownerVersion,
		now,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	if updated != 1 {
		return fmt.Errorf("%s: incomplete report changed concurrently", op)
	}

	return nil
}

// Finish never lets an expired worker overwrite a newer claim.
func Finish(ctx context.Context, q *postgres.Tx, r repo.MerchantProgressDeliveryResult) error {
	const op = "merchantparticipationrp.Finish"

	const query = `
UPDATE merchant_participation_progress_deliveries
SET delivery_status = $4,
    last_error = $5,
    next_attempt_at = $6,
    updated_at = $7
WHERE request_id = $1
  AND owner_version = $2
  AND lock_version = $3
  AND delivery_status = 'pending'
`
	updated, err := q.Exec(
		ctx,
		query,
		r.RequestID,
		r.OwnerVersion,
		r.LockVersion,
		r.Status,
		r.Reason,
		r.NextAttemptAt,
		r.Now,
	)
	if err != nil {
		return fmt.Errorf("%s: finish delivery: %w", op, postgres.MapError(err))
	}

	if updated == 0 {
		return fmt.Errorf("%s: %w", op, repo.ErrStaleProgressClaim)
	}

	if updated != 1 {
		return fmt.Errorf("%s: unexpected row count %d", op, updated)
	}

	return nil
}

// CountBlockedWithPendingSuccessors counts blocked deliveries that keep later
// pending reports undeliverable under strict owner-version ordering.
func CountBlockedWithPendingSuccessors[Q postgres.Queryer](ctx context.Context, q Q) (int64, error) {
	const op = "merchantparticipationrp.CountBlockedWithPendingSuccessors"

	const query = `
SELECT COUNT(*)::bigint AS count
FROM merchant_participation_progress_deliveries blocked
WHERE blocked.delivery_status = 'blocked'
  AND EXISTS (
      SELECT 1
      FROM merchant_participation_progress_deliveries successor
      WHERE successor.request_id = blocked.request_id
        AND successor.owner_version > blocked.owner_version
        AND successor.delivery_status = 'pending'
  )
`

	type countRow struct {
		Count int64 `db:"count"`
	}

	row, err := postgres.QueryOne[countRow](ctx, q, op, query)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	return row.Count, nil
}

// RequeueBlocked returns a blocked delivery to pending for controlled recovery.
// The retry budget resets, but the lock version advances to invalidate old claims
// even before the next worker claims the report.
func RequeueBlocked(
	ctx context.Context,
	q *postgres.Tx,
	id model.MerchantParticipationRequestID,
	ownerVersion int64,
	now time.Time,
	reason string,
) error {
	const op = "merchantparticipationrp.RequeueBlocked"

	const query = `
UPDATE merchant_participation_progress_deliveries
SET delivery_status = 'pending',
    attempt_count = 0,
    lock_version = lock_version + 1,
    next_attempt_at = $3,
    last_error = $4,
    updated_at = $3
WHERE request_id = $1
  AND owner_version = $2
  AND delivery_status = 'blocked'
`
	updated, err := q.Exec(
		ctx,
		query,
		id,
		ownerVersion,
		now,
		reason,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	if updated != 1 {
		return fmt.Errorf("%s: blocked delivery unavailable for requeue", op)
	}

	return nil
}
