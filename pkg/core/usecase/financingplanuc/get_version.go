package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetVersion returns one version of a plan.
func (uc *UseCase) GetVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	const op = "financingplanuc.UseCase.GetVersion"

	if planID.IsZero() || versionID.IsZero() {
		return model.FinancingPlanVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: plan id and version id are required", op),
		)
	}

	var version model.FinancingPlanVersion

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		plansQ := uc.plans.Conn(conn)

		var err error

		version, err = plansQ.GetVersion(ctx, planID, versionID)
		if err != nil {
			return fmt.Errorf("%s: get version: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.FinancingPlanVersion{}, err
	}

	return version, nil
}
