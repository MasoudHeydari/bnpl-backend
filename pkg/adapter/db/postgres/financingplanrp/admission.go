package financingplanrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// LockByIDForAdmission prevents publishing/activating incompatible state while
// allowing different merchants to confirm purchases against the same plan.
func (q txQueryer) LockByIDForAdmission(ctx context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
	const query = `SELECT` + planColumns + `FROM financing_plans WHERE id = $1 FOR SHARE`

	return postgres.QueryOne[model.FinancingPlan](
		ctx,
		q.Tx,
		"fence financing plan for checkout",
		query,
		id,
	)
}
