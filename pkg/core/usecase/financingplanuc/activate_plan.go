package financingplanuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ActivatePlanInput identifies the published version a plan should use.
type ActivatePlanInput struct {
	// CommandID is the stable UUID of this mutation.
	CommandID uuid.UUID

	// Actor is the authenticated administrator.
	Actor model.SubjectID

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

	return runCommand(
		ctx,
		uc,
		input.CommandID,
		input.Actor,
		"finance.plan.activate",
		input,
		func(ctx context.Context, tx repo.Tx, activated *model.FinancingPlan) error {
			if input.PlanID.IsZero() || input.VersionID.IsZero() {
				return cerr.InvalidArgument(
					fmt.Errorf("%s: plan id and version id are required", op),
				)
			}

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

			if err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind); err != nil {
				if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
					return cerr.Conflict(fmt.Errorf("%s: %w", op, err))
				}

				return cerr.InternalError(fmt.Errorf("%s: %w", op, err))
			}

			if next == plan {
				*activated = plan

				return nil
			}

			*activated, err = plansQ.UpdateLifecycle(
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
