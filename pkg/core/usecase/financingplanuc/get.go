package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Get returns a plan with all of its versions.
func (uc *UseCase) Get(ctx context.Context, planID model.FinancingPlanID) (PlanDetail, error) {
	const op = "financingplanuc.UseCase.Get"

	if planID.IsZero() {
		return PlanDetail{}, cerr.InvalidArgument(fmt.Errorf("%s: plan id is required", op))
	}

	var detail PlanDetail

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		plansQ := uc.plans.Conn(conn)

		var err error

		detail.Plan, err = plansQ.GetByID(ctx, planID)
		if err != nil {
			return fmt.Errorf("%s: get plan: %w", op, err)
		}

		detail.Versions, err = plansQ.ListVersions(ctx, planID)
		if err != nil {
			return fmt.Errorf("%s: list versions: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return PlanDetail{}, err
	}

	if detail.Versions == nil {
		detail.Versions = []model.FinancingPlanVersion{}
	}

	return detail, nil
}
