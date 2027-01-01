package merchantacceptancepointrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q queryer[Q]) PlanControl(ctx context.Context, profileID model.MerchantProfileID, pointID model.MerchantAcceptancePointID, planID model.FinancingPlanID) (model.PointPlanControlState, error) {
	const op = "merchantacceptancepointrp.PlanControl"
	const query = `WITH latest AS (
		SELECT DISTINCT ON (axis) axis, blocked, revision FROM merchant_point_plan_controls
		WHERE merchant_profile_id=$1 AND acceptance_point_id=$2 AND financing_plan_id=$3
		ORDER BY axis, revision DESC
	) SELECT COALESCE(max(revision),0) AS revision,
		COALESCE(bool_or(blocked) FILTER (WHERE axis='merchant'),false) AS merchant_paused,
		COALESCE(bool_or(blocked) FILTER (WHERE axis='administrator'),false) AS admin_suspended FROM latest`
	type row struct {
		Revision       int64 `db:"revision"`
		MerchantPaused bool  `db:"merchant_paused"`
		AdminSuspended bool  `db:"admin_suspended"`
	}
	value, err := postgres.QueryOne[row](
		ctx,
		q.db,
		op,
		query,
		profileID,
		pointID,
		planID,
	)
	if err != nil {
		return model.PointPlanControlState{}, err
	}

	return model.PointPlanControlState{Revision: value.Revision, MerchantPaused: value.MerchantPaused, AdminSuspended: value.AdminSuspended}, nil
}

func (q queryer[Q]) HasPlanEligibility(ctx context.Context, profileID model.MerchantProfileID, pointID model.MerchantAcceptancePointID, planID model.FinancingPlanID) (bool, error) {
	const op = "merchantacceptancepointrp.HasPlanEligibility"
	const query = `SELECT EXISTS(SELECT 1 FROM merchant_point_eligibility_history
		WHERE merchant_profile_id=$1 AND acceptance_point_id=$2 AND financing_plan_id=$3) AS present`
	type row struct {
		Present bool `db:"present"`
	}
	value, err := postgres.QueryOne[row](
		ctx,
		q.db,
		op,
		query,
		profileID,
		pointID,
		planID,
	)
	return value.Present, err
}

// RecordPlanControl is serialized by the existing Merchant profile fence.
func (q txQueryer) RecordPlanControl(ctx context.Context, event model.PointPlanControlEvent) error {
	const op = "merchantacceptancepointrp.RecordPlanControl"
	const query = `INSERT INTO merchant_point_plan_controls (
		merchant_profile_id, acceptance_point_id, financing_plan_id, revision, axis, blocked,
		actor_subject_id, actor_tenant_id, actor_context_id, reason, command_id, occurred_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING revision`
	type row struct {
		Revision int64 `db:"revision"`
	}
	_, err := postgres.QueryOne[row](
		ctx,
		q.db,
		op,
		query,
		event.MerchantProfileID,
		event.PointID,
		event.PlanID,
		event.Revision,
		event.Axis,
		event.Blocked,
		event.Actor,
		event.Tenant,
		event.Context,
		event.Reason,
		event.CommandID,
		event.OccurredAt,
	)
	return err
}
