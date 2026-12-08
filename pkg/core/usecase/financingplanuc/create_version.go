package financingplanuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateVersionInput describes the terms of a new draft version.
type CreateVersionInput struct {
	// CommandID is the stable UUID of this mutation.
	CommandID uuid.UUID

	// PlanID identifies the owning plan.
	PlanID model.FinancingPlanID

	// InstallmentCount is the total installment count, including an
	// installment due at purchase.
	InstallmentCount int

	// InitialPaymentRequired reports whether the first installment is due at
	// purchase.
	InitialPaymentRequired bool

	// Schedule is the optional explicit schedule. When nil the canonical
	// monthly schedule for the terms is derived.
	Schedule *model.FinancingSchedule

	// Actor is the authenticated administrator creating the version.
	Actor model.SubjectID
}

// CreateVersion stores the next draft version of a plan. Terms are validated
// against the plan credit kind. Retired plans accept no new versions.
func (uc *UseCase) CreateVersion(
	ctx context.Context,
	input CreateVersionInput,
) (model.FinancingPlanVersion, error) {
	const op = "financingplanuc.UseCase.CreateVersion"

	return runCommand(
		ctx,
		uc,
		input.CommandID,
		input.Actor,
		"finance.version.create",
		input,
		func(ctx context.Context, tx repo.Tx, version *model.FinancingPlanVersion) error {
			if input.PlanID.IsZero() {
				return cerr.InvalidArgument(fmt.Errorf("%s: plan id is required", op))
			}

			plansQ := uc.plans.Tx(tx)

			plan, err := plansQ.LockByID(ctx, input.PlanID)
			if err != nil {
				return fmt.Errorf("%s: lock plan: %w", op, err)
			}

			if plan.Status == model.RetiredFinancingPlanStatus {
				return mapDomainError(fmt.Errorf("%s: %w", op, model.ErrFinancingPlanRetired))
			}

			schedule, err := resolveSchedule(plan.CreditKind, input)
			if err != nil {
				return mapDomainError(fmt.Errorf("%s: %w", op, err))
			}

			err = model.ValidateFinancingPlanTerms(
				plan.CreditKind,
				input.InstallmentCount,
				input.InitialPaymentRequired,
				schedule,
			)
			if err != nil {
				return mapDomainError(fmt.Errorf("%s: %w", op, err))
			}

			scheduleJSON, err := json.Marshal(schedule)
			if err != nil {
				return fmt.Errorf("%s: encode schedule: %w", op, err)
			}

			*version, err = plansQ.CreateVersion(
				ctx,
				plan.ID,
				input.InstallmentCount,
				input.InitialPaymentRequired,
				scheduleJSON,
				input.Actor,
				uc.clock.Now(),
			)
			if err != nil {
				return fmt.Errorf("%s: create version: %w", op, err)
			}

			return nil
		},
	)
}

func resolveSchedule(
	kind model.CreditKind,
	input CreateVersionInput,
) (model.FinancingSchedule, error) {
	if input.Schedule != nil {
		return *input.Schedule, nil
	}

	return model.DefaultFinancingSchedule(kind, input.InstallmentCount, input.InitialPaymentRequired)
}
