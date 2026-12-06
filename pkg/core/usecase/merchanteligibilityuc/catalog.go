package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListCatalog lists the active financing plans visible to the authenticated
// merchant with the catalog rule (visible / requestable) and the merchant's
// own eligibility per plan.
//
// Monthly (pay_next_month) plans are listed as visible but not requestable.
// A merchant without a profile still sees the catalog, without eligibilities.
// An empty catalog is a successful empty list.
func (uc *UseCase) ListCatalog(ctx context.Context, input ListCatalogInput) ([]CatalogEntry, error) {
	const op = "merchanteligibilityuc.UseCase.ListCatalog"

	merchantID, err := merchantFromAuth(op, input.Auth)
	if err != nil {
		return nil, err
	}

	entries := []CatalogEntry{}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := uc.merchantProfile.Conn(conn)
		planQ := uc.financingPlan.Conn(conn)
		eligibilityQ := uc.financingEligible.Conn(conn)

		plans, err := planQ.List(ctx, repo.FinancingPlanListFilter{
			Status: model.ActiveFinancingPlanStatus,
			Limit:  maxCatalogPlans,
		})
		if err != nil {
			return fmt.Errorf("%s: list financing plans: %w", op, err)
		}

		byPlan := map[model.FinancingPlanID]model.MerchantFinancingEligibility{}

		profile, err := profileQ.GetByMerchantID(ctx, merchantID)
		switch {
		case err == nil:
			eligibilities, listErr := eligibilityQ.ListByMerchantProfileID(ctx, profile.ID, "")
			if listErr != nil {
				return fmt.Errorf("%s: list eligibilities: %w", op, listErr)
			}

			for _, eligibility := range eligibilities {
				byPlan[eligibility.FinancingPlanID] = eligibility
			}

		case cerr.IsCode(err, cerr.CodeResourceNotFound):
			// No BNPL profile yet: the catalog is still visible.

		default:
			return fmt.Errorf("%s: load merchant profile: %w", op, err)
		}

		for _, plan := range plans {
			version, err := planQ.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
			if err != nil {
				return fmt.Errorf("%s: load plan version: %w", op, err)
			}

			rule := model.CatalogRuleForFinancingPlan(plan, version.InstallmentCount)
			if !rule.Visible {
				continue
			}

			entry := CatalogEntry{
				Plan:             plan,
				InstallmentCount: version.InstallmentCount,
				Rule:             rule,
			}

			if eligibility, ok := byPlan[plan.ID]; ok {
				entry.Eligibility = &eligibility
			}

			entries = append(entries, entry)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return entries, nil
}
