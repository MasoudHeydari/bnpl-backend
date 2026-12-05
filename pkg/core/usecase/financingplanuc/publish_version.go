package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PublishVersionInput identifies the draft version to publish.
type PublishVersionInput struct {
	// PlanID identifies the owning plan.
	PlanID model.FinancingPlanID

	// VersionID identifies the draft version.
	VersionID model.FinancingPlanVersionID

	// Actor is the authenticated administrator publishing the version.
	Actor model.SubjectID
}

// PublishVersion makes a draft version immutable. Publishing an already
// published version, or a version of a retired plan, is reported as a conflict.
// Publication does not change which version financing uses; ActivatePlan does.
func (uc *UseCase) PublishVersion(
	ctx context.Context,
	input PublishVersionInput,
) (model.FinancingPlanVersion, error) {
	const op = "financingplanuc.UseCase.PublishVersion"

	if input.PlanID.IsZero() || input.VersionID.IsZero() {
		return model.FinancingPlanVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: plan id and version id are required", op),
		)
	}

	if input.Actor.IsZero() {
		return model.FinancingPlanVersion{}, cerr.InvalidArgument(fmt.Errorf("%s: actor is required", op))
	}

	var published model.FinancingPlanVersion

	err := uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		plansQ := uc.plans.Tx(tx)

		plan, err := plansQ.LockByID(ctx, input.PlanID)
		if err != nil {
			return fmt.Errorf("%s: lock plan: %w", op, err)
		}

		if plan.Status == model.RetiredFinancingPlanStatus {
			return mapDomainError(fmt.Errorf("%s: %w", op, model.ErrFinancingPlanRetired))
		}

		version, err := plansQ.LockVersion(ctx, plan.ID, input.VersionID)
		if err != nil {
			return fmt.Errorf("%s: lock version: %w", op, err)
		}

		now := uc.clock.Now()

		next, err := version.Publish(input.Actor, now)
		if err != nil {
			return mapDomainError(fmt.Errorf("%s: %w", op, err))
		}

		published, err = plansQ.MarkVersionPublished(ctx, version.ID, *next.PublishedAt, *next.PublishedBy)
		if err != nil {
			return fmt.Errorf("%s: mark version published: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.FinancingPlanVersion{}, err
	}

	return published, nil
}
