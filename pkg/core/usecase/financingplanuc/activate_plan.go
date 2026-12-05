package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ActivatePlanInput identifies the published version a plan should use.
type ActivatePlanInput struct {
	// PlanID identifies the plan.
	PlanID model.FinancingPlanID

	// VersionID identifies the published version to make current.
	VersionID model.FinancingPlanVersionID
}

// ActivatePlan makes a published version the plan's current version and marks
// the plan active. It can be repeated to move an active plan to a newer
// published version. It fails with a conflict for retired plans, unpublished
// versions, and credit kinds that are not financially enabled.
func (uc *UseCase) ActivatePlan(
	ctx context.Context,
	input ActivatePlanInput,
) (model.FinancingPlan, error) {
	const op = "financingplanuc.UseCase.ActivatePlan"

	if input.PlanID.IsZero() || input.VersionID.IsZero() {
		return model.FinancingPlan{}, cerr.InvalidArgument(
			fmt.Errorf("%s: plan id and version id are required", op),
		)
	}

	var activated model.FinancingPlan

	err := uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		plansQ := uc.plans.Tx(tx)

		plan, err := plansQ.LockByID(ctx, input.PlanID)
		if err != nil {
			return fmt.Errorf("%s: lock plan: %w", op, err)
		}

		version, err := plansQ.GetVersion(ctx, plan.ID, input.VersionID)
		if err != nil {
			return fmt.Errorf("%s: get version: %w", op, err)
		}

		next, err := plan.ActivateVersion(version, uc.clock.Now())
		if err != nil {
			return mapDomainError(fmt.Errorf("%s: %w", op, err))
		}

		if next == plan {
			activated = plan

			return nil
		}

		activated, err = plansQ.UpdateLifecycle(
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

	return activated, nil
}
