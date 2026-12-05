package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RetirePlan moves a plan to its terminal retired state. The plan, its
// versions, and its last current version stay readable for history. Retiring a
// retired plan is idempotent.
func (uc *UseCase) RetirePlan(
	ctx context.Context,
	planID model.FinancingPlanID,
) (model.FinancingPlan, error) {
	const op = "financingplanuc.UseCase.RetirePlan"

	if planID.IsZero() {
		return model.FinancingPlan{}, cerr.InvalidArgument(fmt.Errorf("%s: plan id is required", op))
	}

	var retired model.FinancingPlan

	err := uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		plansQ := uc.plans.Tx(tx)

		plan, err := plansQ.LockByID(ctx, planID)
		if err != nil {
			return fmt.Errorf("%s: lock plan: %w", op, err)
		}

		next := plan.Retire(uc.clock.Now())
		if next == plan {
			retired = plan

			return nil
		}

		retired, err = plansQ.UpdateLifecycle(
			ctx,
			plan.ID,
			next.Status,
			next.CurrentVersion,
			next.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("%s: update plan lifecycle: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.FinancingPlan{}, err
	}

	return retired, nil
}
