package financingplanuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RetirePlanInput identifies the administrative command and plan.
type RetirePlanInput struct {
	CommandID uuid.UUID
	Actor     model.SubjectID
	PlanID    model.FinancingPlanID
}

// RetirePlan moves a plan to its terminal retired state. The plan, its
// versions, and its last current version stay readable for history. Retiring a
// retired plan is idempotent.
func (uc *UseCase) RetirePlan(
	ctx context.Context,
	input RetirePlanInput,
) (model.FinancingPlan, error) {
	const op = "financingplanuc.UseCase.RetirePlan"

	return runCommand(
		ctx,
		uc,
		input.CommandID,
		input.Actor,
		"finance.plan.retire",
		input,
		func(ctx context.Context, tx repo.Tx, retired *model.FinancingPlan) error {
			if input.PlanID.IsZero() {
				return cerr.InvalidArgument(fmt.Errorf("%s: plan id is required", op))
			}

			plansQ := uc.plans.Tx(tx)

			plan, err := plansQ.LockByID(ctx, input.PlanID)
			if err != nil {
				return fmt.Errorf("%s: lock plan: %w", op, err)
			}

			next := plan.Retire(uc.clock.Now())
			if next == plan {
				*retired = plan

				return nil
			}

			*retired, err = plansQ.UpdateLifecycle(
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
		},
	)
}
