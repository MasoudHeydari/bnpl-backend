package merchantacceptancepointrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const suspensionColumns = `decision_id,acceptance_point_id,merchant_profile_id,external_merchant_id,external_sales_channel_id,point_revision,generation,
    actor_subject_id,actor_tenant_id,actor_context_id,public_reason,internal_note,created_at,released_decision_id,released_at`
const reviewColumns = `id,suspension_decision_id,requester_subject_id,requester_tenant_id,requester_context_id,explanation,requested_at,
    resolution_decision_id,resolution,reviewer_subject_id,reviewer_tenant_id,reviewer_context_id,public_reason,internal_note,resolved_at`

func (q queryer[Q]) GetOpenChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (model.PointChannelSuspension, error) {
	const op = "merchantacceptancepointrp.GetOpenChannelSuspension"
	const query = `SELECT ` + suspensionColumns + ` FROM merchant_point_channel_suspensions WHERE external_merchant_id=$1 AND external_sales_channel_id=$2 AND released_decision_id IS NULL`
	return postgres.QueryOne[model.PointChannelSuspension](ctx, q.db, op, query, owner, channel)
}

func (q queryer[Q]) GetChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, id model.DecisionID) (model.PointChannelSuspension, error) {
	const op = "merchantacceptancepointrp.GetChannelSuspension"
	const query = `SELECT ` + suspensionColumns + ` FROM merchant_point_channel_suspensions WHERE external_merchant_id=$1 AND decision_id=$2`
	return postgres.QueryOne[model.PointChannelSuspension](ctx, q.db, op, query, owner, id)
}

func (q queryer[Q]) GetSuspensionReview(ctx context.Context, suspension model.DecisionID, id uuid.UUID) (model.PointSuspensionReview, error) {
	const op = "merchantacceptancepointrp.GetSuspensionReview"
	const query = `SELECT ` + reviewColumns + ` FROM merchant_point_suspension_reviews WHERE suspension_decision_id=$1 AND id=$2`
	return postgres.QueryOne[model.PointSuspensionReview](ctx, q.db, op, query, suspension, id)
}

func (q queryer[Q]) ListSuspensionReviews(
	ctx context.Context,
	suspension model.DecisionID,
	before *time.Time,
	beforeID uuid.UUID,
	limit int,
) ([]model.PointSuspensionReview, error) {
	const op = "merchantacceptancepointrp.ListSuspensionReviews"
	const query = `SELECT ` + reviewColumns + ` FROM merchant_point_suspension_reviews
        WHERE suspension_decision_id=$1 AND ($2::timestamptz IS NULL OR (requested_at,id)<($2,$3))
        ORDER BY requested_at DESC,id DESC LIMIT $4`
	return postgres.QueryAll[model.PointSuspensionReview](
		ctx,
		q.db,
		op,
		query,
		suspension,
		postgres.Nullable(before),
		beforeID,
		limit,
	)
}

func (q txQueryer) RecordChannelSuspension(ctx context.Context, suspension model.PointChannelSuspension) error {
	const op = "merchantacceptancepointrp.RecordChannelSuspension"
	const query = `INSERT INTO merchant_point_channel_suspensions (` + suspensionColumns + `)
        VALUES ($1,$2,$3,$4,$5,$6,1,$7,$8,$9,$10,$11,$12,NULL,NULL)`
	_, err := q.db.Exec(
		ctx,
		query,
		suspension.DecisionID,
		suspension.PointID,
		suspension.ProfileID,
		suspension.MerchantID,
		suspension.ChannelID,
		suspension.PointRevision,
		suspension.Actor,
		suspension.Tenant,
		suspension.Context,
		suspension.PublicReason,
		suspension.InternalNote,
		suspension.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	return nil
}

func (q txQueryer) RecordSuspensionReview(ctx context.Context, review model.PointSuspensionReview) error {
	const op = "merchantacceptancepointrp.RecordSuspensionReview"
	const query = `INSERT INTO merchant_point_suspension_reviews(id,suspension_decision_id,requester_subject_id,requester_tenant_id,requester_context_id,explanation,requested_at)
        VALUES($1,$2,$3,$4,$5,$6,$7)`
	_, err := q.db.Exec(
		ctx,
		query,
		review.ID,
		review.SuspensionDecision,
		review.Requester,
		review.RequesterTenant,
		review.RequesterContext,
		review.Explanation,
		review.RequestedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	return nil
}

func (q txQueryer) ResolveSuspensionReview(ctx context.Context, review model.PointSuspensionReview) error {
	const op = "merchantacceptancepointrp.ResolveSuspensionReview"
	const query = `UPDATE merchant_point_suspension_reviews SET resolution_decision_id=$3,resolution=$4,reviewer_subject_id=$5,
        reviewer_tenant_id=$6,reviewer_context_id=$7,public_reason=$8,internal_note=$9,resolved_at=$10
        WHERE id=$1 AND suspension_decision_id=$2 AND resolution_decision_id IS NULL`
	affected, err := q.db.Exec(
		ctx,
		query,
		review.ID,
		review.SuspensionDecision,
		postgres.Nullable(review.ResolutionDecision),
		postgres.Nullable(review.Resolution),
		postgres.Nullable(review.Reviewer),
		postgres.Nullable(review.ReviewerTenant),
		postgres.Nullable(review.ReviewerContext),
		postgres.Nullable(review.PublicReason),
		postgres.Nullable(review.InternalNote),
		postgres.Nullable(review.ResolvedAt),
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: review is no longer open", op))
	}

	return nil
}

func (q txQueryer) ReleaseChannelSuspension(ctx context.Context, suspension, release model.DecisionID, at time.Time) error {
	const op = "merchantacceptancepointrp.ReleaseChannelSuspension"
	const query = `UPDATE merchant_point_channel_suspensions SET released_decision_id=$2,released_at=$3
        WHERE decision_id=$1 AND released_decision_id IS NULL`
	affected, err := q.db.Exec(ctx, query, suspension, release, at)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: suspension is no longer open", op))
	}

	return nil
}

func (q queryer[Q]) GetLatestChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (model.PointChannelSuspension, error) {
	const op = "merchantacceptancepointrp.GetLatestChannelSuspension"
	const query = `SELECT ` + suspensionColumns + ` FROM merchant_point_channel_suspensions
        WHERE external_merchant_id=$1 AND external_sales_channel_id=$2
        ORDER BY (released_decision_id IS NULL) DESC,created_at DESC,decision_id DESC LIMIT 1`
	return postgres.QueryOne[model.PointChannelSuspension](ctx, q.db, op, query, owner, channel)
}

func (q queryer[Q]) ListPointLifecycle(ctx context.Context, profile model.MerchantProfileID, point model.MerchantAcceptancePointID, beforeRevision int64, limit int) ([]repo.PointLifecycleHistoryRow, error) {
	const op = "merchantacceptancepointrp.ListPointLifecycle"
	const query = `SELECT acceptance_point_id,revision,from_status,to_status,decision_id,actor_type,actor_subject_id,
        actor_tenant_id,actor_context_id,reason_code,public_reason,internal_note,occurred_at,activation_evidence
        FROM merchant_acceptance_point_lifecycle WHERE merchant_profile_id=$1 AND acceptance_point_id=$2
        AND ($3::bigint=0 OR revision<$3) ORDER BY revision DESC LIMIT $4`
	return postgres.QueryAll[repo.PointLifecycleHistoryRow](
		ctx,
		q.db,
		op,
		query,
		profile,
		point,
		beforeRevision,
		limit,
	)
}

func (q queryer[Q]) ListChannelSuspensions(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID, beforeGeneration int64, limit int) ([]model.PointChannelSuspension, error) {
	const op = "merchantacceptancepointrp.ListChannelSuspensions"
	const query = `SELECT ` + suspensionColumns + ` FROM merchant_point_channel_suspensions
		WHERE external_merchant_id=$1 AND external_sales_channel_id=$2 AND ($3::bigint=0 OR generation<$3)
		ORDER BY generation DESC LIMIT $4`
	return postgres.QueryAll[model.PointChannelSuspension](ctx, q.db, op, query, owner, channel, beforeGeneration, limit)
}

func (q queryer[Q]) HasOpenSuspensionReview(ctx context.Context, suspension model.DecisionID) (bool, error) {
	const op = "merchantacceptancepointrp.HasOpenSuspensionReview"
	const query = `SELECT EXISTS(SELECT 1 FROM merchant_point_suspension_reviews WHERE suspension_decision_id=$1 AND resolution_decision_id IS NULL) AS present`
	type result struct {
		Present bool `db:"present"`
	}
	row, err := postgres.QueryOne[result](ctx, q.db, op, query, suspension)
	return row.Present, err
}

func (q queryer[Q]) ListAdminSuspensionReviews(ctx context.Context, filter repo.PointSuspensionReviewFilter, page pagination.KeysetRequest) ([]repo.PointSuspensionReviewRow, error) {
	const op = "merchantacceptancepointrp.ListAdminSuspensionReviews"
	const base = `SELECT r.id,r.suspension_decision_id,r.requester_subject_id,r.requester_tenant_id,r.requester_context_id,r.explanation,r.requested_at,
		r.resolution_decision_id,r.resolution,r.reviewer_subject_id,r.reviewer_tenant_id,r.reviewer_context_id,r.public_reason,r.internal_note,r.resolved_at,
		s.external_merchant_id,s.acceptance_point_id,s.external_sales_channel_id
		FROM merchant_point_suspension_reviews r JOIN merchant_point_channel_suspensions s ON s.decision_id=r.suspension_decision_id
		WHERE ($1::uuid IS NULL OR s.external_merchant_id=$1) AND ($2::uuid IS NULL OR s.acceptance_point_id=$2)
		AND ($3::text='' OR s.external_sales_channel_id=$3) AND ($4::uuid IS NULL OR r.id=$4)
		AND ($5::text='' OR COALESCE(r.resolution,'pending')=$5)`
	var afterTime *time.Time
	var afterID uuid.UUID
	if page.HasAfter() {
		stamp, err := time.Parse(time.RFC3339Nano, page.AfterCreatedAt)
		if err != nil {
			return nil, cerr.InvalidArgument(pagination.ErrInvalidKeyset)
		}
		id, err := uuid.Parse(page.AfterID)
		if err != nil {
			return nil, cerr.InvalidArgument(pagination.ErrInvalidKeyset)
		}
		afterTime, afterID = &stamp, id
	}
	query := base + ` AND ($6::timestamptz IS NULL OR (r.requested_at,r.id)<($6,$7)) ORDER BY r.requested_at DESC,r.id DESC LIMIT $8`
	if page.Order == pagination.OrderAsc {
		query = base + ` AND ($6::timestamptz IS NULL OR (r.requested_at,r.id)>($6,$7)) ORDER BY r.requested_at ASC,r.id ASC LIMIT $8`
	}
	return postgres.QueryAll[repo.PointSuspensionReviewRow](ctx, q.db, op, query,
		postgres.Nullable(filter.MerchantID), postgres.Nullable(filter.PointID), filter.ChannelID, postgres.Nullable(filter.ReviewID), filter.Status,
		postgres.Nullable(afterTime), afterID, page.Limit+1)
}
