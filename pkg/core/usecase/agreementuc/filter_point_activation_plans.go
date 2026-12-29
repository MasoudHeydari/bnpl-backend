package agreementuc

import (
	"context"
	"errors"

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
	out := make([]model.PointActivationPlanSelection, 0, len(ordered))
	for _, choice := range ordered {
		plan, err := q.LockByID(ctx, choice.PlanID)
		if err != nil {
			return nil, err
		}
		version, err := q.GetVersion(ctx, choice.PlanID, choice.PlanVersionID)
		if err != nil {
			return nil, err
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
