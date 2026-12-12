package financingplanuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePlanInput describes a new Financing Plan.
type CreatePlanInput struct {
	// CommandID is the stable UUID of this mutation.
	CommandID uuid.UUID

	// Actor is the authenticated administrator.
	Actor model.SubjectID

	// Code is the unique stable machine code.
	Code string

	// Name is the human-readable plan name.
	Name string

	// CreditKind is the registered credit kind the plan finances.
	CreditKind model.CreditKind

	// Catalog explicitly controls visibility and the ability to request evaluation.
	Catalog model.FinancingPlanCatalogRule
}

// CreatePlan stores a new draft plan. A plan has no version and is not usable
// until a version is published and the plan is activated. A duplicate code is
// reported as a conflict.
func (uc *UseCase) CreatePlan(ctx context.Context, input CreatePlanInput) (model.FinancingPlan, error) {
	const op = "financingplanuc.UseCase.CreatePlan"

	input.Code = strings.TrimSpace(input.Code)
	input.Name = strings.TrimSpace(input.Name)

	return runCommand(
		ctx,
		uc,
		input.CommandID,
		input.Actor,
		"finance.plan.create",
		input,
		func(ctx context.Context, tx repo.Tx, plan *model.FinancingPlan) error {
			err := model.ValidateFinancingPlanCode(input.Code)
			if err != nil {
				return mapDomainError(fmt.Errorf("%s: %w", op, err))
			}

			err = model.ValidateFinancingPlanName(input.Name)
			if err != nil {
				return mapDomainError(fmt.Errorf("%s: %w", op, err))
			}

			if !input.CreditKind.IsValid() {
				return cerr.InvalidArgument(
					fmt.Errorf("%s: unregistered credit kind %q", op, input.CreditKind),
				)
			}

			if input.Catalog.Requestable && !input.Catalog.Visible {
				return cerr.InvalidArgument(fmt.Errorf("%s: a requestable plan must also be visible", op))
			}

			plansQ := uc.plans.Tx(tx)

			*plan, err = plansQ.Create(
				ctx,
				input.Code,
				input.Name,
				input.CreditKind,
				model.DraftFinancingPlanStatus,
				input.Catalog,
				uc.clock.Now(),
			)
			if err != nil {
				return fmt.Errorf("%s: create plan: %w", op, err)
			}

			return nil
		},
	)
}
