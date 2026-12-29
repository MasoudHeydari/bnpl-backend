package merchantacceptancepointrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (q txQueryer) LatestEligibilities(
	ctx context.Context,
	profile model.MerchantProfileID,
	point model.MerchantAcceptancePointID,
	selections []model.PointActivationPlanSelection,
) ([]model.PointEligibilityEvent, error) {
	plans := make([]model.FinancingPlanID, 0, len(selections))
	versions := make([]model.FinancingPlanVersionID, 0, len(selections))
	for _, selection := range selections {
		plans = append(plans, selection.PlanID)
		versions = append(versions, selection.PlanVersionID)
	}
	const query = `SELECT DISTINCT ON (h.financing_plan_id,h.financing_plan_version_id)
		h.financing_plan_id,h.financing_plan_version_id,h.status,h.source,h.revision,h.actor_subject_id,h.command_id,h.occurred_at
		FROM merchant_point_eligibility_history h
		JOIN unnest($3::uuid[], $4::uuid[]) AS req(plan_id,version_id)
			ON h.financing_plan_id=req.plan_id AND h.financing_plan_version_id=req.version_id
		WHERE h.merchant_profile_id=$1 AND h.acceptance_point_id=$2 AND h.channel='payment_link'
		ORDER BY h.financing_plan_id,h.financing_plan_version_id,h.revision DESC`
	type row struct {
		Plan       model.FinancingPlanID        `db:"financing_plan_id"`
		Version    model.FinancingPlanVersionID `db:"financing_plan_version_id"`
		Status     model.EligibilityStatus      `db:"status"`
		Source     model.PointEligibilitySource `db:"source"`
		Revision   int64                        `db:"revision"`
		Actor      model.SubjectID              `db:"actor_subject_id"`
		CommandID  uuid.UUID                    `db:"command_id"`
		OccurredAt time.Time                    `db:"occurred_at"`
	}
	rows, err := postgres.QueryAll[row](ctx, q.db, "read latest exact Point eligibilities", query, profile, point, plans, versions)
	if err != nil {
		return nil, err
	}
	out := make([]model.PointEligibilityEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.PointEligibilityEvent{
			Scope:  model.PointEligibilityScope{MerchantProfileID: profile, AcceptancePointID: point, PlanID: r.Plan, PlanVersionID: r.Version},
			Status: r.Status, Source: r.Source, Revision: r.Revision, Actor: r.Actor, CommandID: r.CommandID, OccurredAt: r.OccurredAt.UTC(),
		})
	}
	return out, nil
}

func (q txQueryer) PlanControls(
	ctx context.Context,
	profile model.MerchantProfileID,
	point model.MerchantAcceptancePointID,
	plans []model.FinancingPlanID,
) ([]repo.PointPlanControlRecord, error) {
	const query = `WITH latest AS (
		SELECT DISTINCT ON (financing_plan_id,axis) financing_plan_id,axis,blocked,revision
		FROM merchant_point_plan_controls
		WHERE merchant_profile_id=$1 AND acceptance_point_id=$2 AND financing_plan_id=ANY($3::uuid[])
		ORDER BY financing_plan_id,axis,revision DESC
	) SELECT financing_plan_id,COALESCE(max(revision),0) AS revision,
		COALESCE(bool_or(blocked) FILTER (WHERE axis='merchant'),false) AS merchant_paused,
		COALESCE(bool_or(blocked) FILTER (WHERE axis='administrator'),false) AS admin_suspended
		FROM latest GROUP BY financing_plan_id ORDER BY financing_plan_id`
	type row struct {
		Plan           model.FinancingPlanID `db:"financing_plan_id"`
		Revision       int64                 `db:"revision"`
		MerchantPaused bool                  `db:"merchant_paused"`
		AdminSuspended bool                  `db:"admin_suspended"`
	}
	rows, err := postgres.QueryAll[row](ctx, q.db, "read Point plan control axes", query, profile, point, plans)
	if err != nil {
		return nil, err
	}
	out := make([]repo.PointPlanControlRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, repo.PointPlanControlRecord{PlanID: r.Plan, State: model.PointPlanControlState{
			Revision: r.Revision, MerchantPaused: r.MerchantPaused, AdminSuspended: r.AdminSuspended,
		}})
	}
	return out, nil
}
