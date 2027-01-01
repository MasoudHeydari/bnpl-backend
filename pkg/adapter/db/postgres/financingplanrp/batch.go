package financingplanrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) LockByIDs(ctx context.Context, ids []model.FinancingPlanID) ([]model.FinancingPlan, error) {
	const query = `SELECT` + planColumns + `FROM financing_plans WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`
	return postgres.QueryAll[model.FinancingPlan](ctx, q.Tx, "lock exact financing plans", query, ids)
}

func (q txQueryer) GetVersionsByIDs(ctx context.Context, ids []model.FinancingPlanVersionID) ([]model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions WHERE id = ANY($1::uuid[]) ORDER BY plan_id, id`
	return postgres.QueryAll[model.FinancingPlanVersion](ctx, q.Tx, "read exact plan versions", query, ids)
}

func (q txQueryer) GetCurrentVersionsByPlanIDs(ctx context.Context, ids []model.FinancingPlanID) ([]model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions
		WHERE (plan_id, version) IN (SELECT id, current_version FROM financing_plans WHERE id = ANY($1::uuid[]))
		ORDER BY plan_id`
	return postgres.QueryAll[model.FinancingPlanVersion](ctx, q.Tx, "read current versions of locked plans", query, ids)
}
