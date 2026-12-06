package decisionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// merchantAllowsCreditKind reports whether the merchant may offer at least one
// ACTIVE Financing Plan of the requested credit kind with an approved Phase 3
// financing eligibility. Channel eligibility is enforced separately at checkout
// admission. This check does NOT authorize FC allocations.
func merchantAllowsCreditKind(
	ctx context.Context,
	financingQ repo.MerchantFinancingEligibilityQueryer,
	planQ repo.FinancingPlanQueryer,
	merchant model.MerchantProfileID,
	kind model.CreditKind,
) (bool, error) {
	const op = "decisionuc.merchantAllowsCreditKind"

	rows, err := financingQ.ListByMerchantProfileID(
		ctx,
		merchant,
		model.ApprovedEligibilityStatus,
	)
	if err != nil {
		return false, fmt.Errorf("%s: list approved financing eligibilities: %w", op, err)
	}

	for _, row := range rows {
		plan, err := planQ.GetByID(ctx, row.FinancingPlanID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				continue
			}

			return false, fmt.Errorf("%s: load financing plan: %w", op, err)
		}

		if plan.CreditKind == kind && plan.Status == model.ActiveFinancingPlanStatus {
			return true, nil
		}
	}

	return false, nil
}
