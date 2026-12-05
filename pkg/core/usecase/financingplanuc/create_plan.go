package financingplanuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePlanInput describes a new Financing Plan.
type CreatePlanInput struct {
	// Code is the unique stable machine code.
	Code string

	// Name is the human-readable plan name.
	Name string

	// CreditKind is the registered credit kind the plan finances.
	CreditKind model.CreditKind
}

// CreatePlan stores a new draft plan. A plan has no version and is not usable
// until a version is published and the plan is activated. A duplicate code is
// reported as a conflict.
func (uc *UseCase) CreatePlan(ctx context.Context, input CreatePlanInput) (model.FinancingPlan, error) {
	const op = "financingplanuc.UseCase.CreatePlan"

	input.Code = strings.TrimSpace(input.Code)
	input.Name = strings.TrimSpace(input.Name)

	err := model.ValidateFinancingPlanCode(input.Code)
	if err != nil {
		return model.FinancingPlan{}, mapDomainError(fmt.Errorf("%s: %w", op, err))
	}

	err = model.ValidateFinancingPlanName(input.Name)
	if err != nil {
		return model.FinancingPlan{}, mapDomainError(fmt.Errorf("%s: %w", op, err))
	}

	if !input.CreditKind.IsValid() {
		return model.FinancingPlan{}, cerr.InvalidArgument(
			fmt.Errorf("%s: unregistered credit kind %q", op, input.CreditKind),
		)
	}

	var plan model.FinancingPlan

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		plansQ := uc.plans.Tx(tx)

		var err error

		plan, err = plansQ.Create(
			ctx,
			input.Code,
			input.Name,
			input.CreditKind,
			model.DraftFinancingPlanStatus,
			uc.clock.Now(),
		)
		if err != nil {
			return fmt.Errorf("%s: create plan: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.FinancingPlan{}, err
	}

	return plan, nil
}
