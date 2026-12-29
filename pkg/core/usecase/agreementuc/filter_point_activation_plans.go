package agreementuc

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// FilterPointActivationPlans excludes only currently unavailable commercial
// policies for already selected exact plan versions. It never selects a new
// plan or hides configuration conflicts and infrastructure failures.
func FilterPointActivationPlans(ctx context.Context, tx repo.Tx, sources PointAnnexDraftSources, point model.MerchantAcceptancePoint, selected []model.PointActivationPlanSelection) ([]model.PointActivationPlanSelection, error) {
	if len(selected) == 0 {
		return nil, nil
	}
	ordered, err := model.CanonicalPointActivationPlans(selected)
	if err != nil {
		return nil, err
	}
	q := sources.Plans.Tx(tx)
	planIDs := make([]model.FinancingPlanID, 0, len(ordered))
	versionIDs := make([]model.FinancingPlanVersionID, 0, len(ordered))
	for _, choice := range ordered {
		planIDs = append(planIDs, choice.PlanID)
		versionIDs = append(versionIDs, choice.PlanVersionID)
	}
	plans, err := q.LockByIDs(ctx, planIDs)
	if err != nil {
		return nil, err
	}
	versions, err := q.GetVersionsByIDs(ctx, versionIDs)
	if err != nil {
		return nil, err
	}
	byPlan := make(map[model.FinancingPlanID]model.FinancingPlan, len(plans))
	for _, plan := range plans {
		byPlan[plan.ID] = plan
	}
	byVersion := make(map[model.FinancingPlanVersionID]model.FinancingPlanVersion, len(versions))
	for _, version := range versions {
		byVersion[version.ID] = version
	}

	out := make([]model.PointActivationPlanSelection, 0, len(ordered))
	for _, choice := range ordered {
		plan, ok := byPlan[choice.PlanID]
		version, versionOK := byVersion[choice.PlanVersionID]
		if !ok || !versionOK || version.PlanID != plan.ID {
			return nil, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
		}
		if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion != version.Version || !version.IsPublished() {
			continue
		}
		terms, evidence, err := sources.Policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
		if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if terms.AcceptancePointID != point.ID || !terms.PurchaseLimits.Valid() || terms.PurchaseLimits.Currency != terms.Currency || len(evidence) == 0 {
			return nil, model.ErrPointTermsNotCovered
		}
		schedule, err := version.ExecutableCheckoutSchedule(plan.CreditKind)
		if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !terms.PurchaseLimits.AllowsPlan(plan.CreditKind, schedule) {
			continue
		}
		out = append(out, choice)
	}
	return out, nil
}
