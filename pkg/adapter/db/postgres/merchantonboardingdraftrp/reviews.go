package merchantonboardingdraftrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q reader[Q]) LatestReview(ctx context.Context, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID) (model.OnboardingApplicationReview, error) {
	const op = "merchantonboardingdraftrp.LatestReview"
	const query = `SELECT draft_id, external_merchant_id, revision, stage, status, reason_code, reason, actor_type, actor_subject_id, actor_tenant_id, actor_context_id, command_id, occurred_at, decision_id
        FROM merchant_onboarding_reviews WHERE external_merchant_id=$1 AND draft_id=$2 ORDER BY revision DESC LIMIT 1`
	event, err := postgres.QueryOne[model.OnboardingApplicationReview](ctx, q.db, op, query, owner, id)
	if err != nil {
		return model.OnboardingApplicationReview{}, err
	}
	event.OccurredAt = event.OccurredAt.UTC()
	return event, nil
}

func (q writer) AppendReview(ctx context.Context, event model.OnboardingApplicationReview) error {
	const op = "merchantonboardingdraftrp.AppendReview"
	const query = `INSERT INTO merchant_onboarding_reviews(draft_id,external_merchant_id,revision,stage,status,reason_code,reason,actor_type,actor_subject_id,actor_tenant_id,actor_context_id,command_id,occurred_at,decision_id)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`
	_, err := q.db.Exec(ctx, query, event.DraftID, event.MerchantID, event.Revision, event.Stage, event.Status, event.ReasonCode, event.Reason, event.ActorType, event.Actor, event.Tenant, event.Context, event.CommandID, event.OccurredAt, postgres.Nullable(event.DecisionID))
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}
	return nil
}

// ListReviews reads the exact application's newest immutable review events.
func (q reader[Q]) ListReviews(ctx context.Context, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID, beforeRevision int64, limit int) ([]model.OnboardingApplicationReview, error) {
	const op = "merchantonboardingdraftrp.ListReviews"
	const query = `SELECT draft_id, external_merchant_id, revision, stage, status, reason_code, reason, actor_type, actor_subject_id, actor_tenant_id, actor_context_id, command_id, occurred_at, decision_id
        FROM merchant_onboarding_reviews WHERE external_merchant_id=$1 AND draft_id=$2 AND ($3::bigint=0 OR revision<$3) ORDER BY revision DESC LIMIT $4`
	rows, err := postgres.QueryAll[model.OnboardingApplicationReview](ctx, q.db, op, query, owner, id, beforeRevision, limit)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].OccurredAt = rows[i].OccurredAt.UTC()
	}
	return rows, nil
}
