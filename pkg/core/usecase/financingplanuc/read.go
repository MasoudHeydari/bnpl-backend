package financingplanuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// DefaultListLimit is the page size used when ListInput.Limit is zero.
	DefaultListLimit = 50

	// MaxListLimit is the largest accepted page size.
	MaxListLimit = 100
)

// ListInput filters a plan listing.
type ListInput struct {
	// Status keeps only plans in this status when set.
	Status model.FinancingPlanStatus

	// CreditKind keeps only plans financing this credit kind when set.
	CreditKind model.CreditKind

	// AfterCode is the exclusive keyset cursor returned by a previous page.
	AfterCode string

	// Limit is the page size; zero selects DefaultListLimit.
	Limit int
}

// ListOutput is one page of plans.
type ListOutput struct {
	// Plans lists the plans ordered by code. It is never nil.
	Plans []model.FinancingPlan `json:"plans"`

	// NextAfterCode is the cursor for the next page; empty on the last page.
	NextAfterCode string `json:"next_after_code,omitempty"`
}

// PlanDetail is a plan together with all of its versions.
type PlanDetail struct {
	// Plan is the plan identity and lifecycle.
	Plan model.FinancingPlan `json:"plan"`

	// Versions lists every version ordered by version number. It is never nil.
	Versions []model.FinancingPlanVersion `json:"versions"`
}

// List returns one page of plans. An empty result is a successful empty page.
func (uc *UseCase) List(ctx context.Context, input ListInput) (ListOutput, error) {
	const op = "financingplanuc.UseCase.List"

	limit := input.Limit
	if limit == 0 {
		limit = DefaultListLimit
	}

	if limit < 1 || limit > MaxListLimit {
		return ListOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: limit must be between 1 and %d", op, MaxListLimit),
		)
	}

	if input.Status != "" && !input.Status.IsValid() {
		return ListOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, model.ErrInvalidFinancingPlanStatus))
	}

	if input.CreditKind != "" && !input.CreditKind.IsValid() {
		return ListOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: unregistered credit kind %q", op, input.CreditKind),
		)
	}

	var plans []model.FinancingPlan

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		plansQ := uc.plans.Conn(conn)

		var err error

		plans, err = plansQ.List(ctx, repo.FinancingPlanListFilter{
			Status:     input.Status,
			CreditKind: input.CreditKind,
			AfterCode:  input.AfterCode,
			Limit:      limit + 1,
		})
		if err != nil {
			return fmt.Errorf("%s: list plans: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return ListOutput{}, err
	}

	output := ListOutput{Plans: []model.FinancingPlan{}}

	if len(plans) > limit {
		plans = plans[:limit]
		output.NextAfterCode = plans[limit-1].Code
	}

	output.Plans = append(output.Plans, plans...)

	return output, nil
}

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
