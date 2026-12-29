package merchantacceptancepointrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReadLivePlanSelections enumerates separate currently effective Annexes under
// the exact Point's current security revision. It is not a financial quote.
func (*Repo) ReadLivePlanSelections(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope, at time.Time) ([]model.PointActivationPlanSelection, error) {
	const op = "merchantacceptancepointrp.ReadLivePlanSelections"
	const statement = `
SELECT live.plan_id, live.plan_version_id
FROM merchant_acceptance_points p
JOIN LATERAL (
    SELECT e.revision,e.to_status FROM merchant_acceptance_point_lifecycle e
    WHERE e.acceptance_point_id=p.id ORDER BY e.revision DESC LIMIT 1
) latest ON latest.to_status='active'
CROSS JOIN LATERAL bnpl.point_live_plan_evidence(p.id,latest.revision,$4) live
WHERE p.id=$1 AND p.merchant_profile_id=$2 AND p.external_merchant_id=$3
ORDER BY live.plan_id`
	type row struct {
		PlanID    model.FinancingPlanID        `db:"plan_id"`
		VersionID model.FinancingPlanVersionID `db:"plan_version_id"`
	}
	rows, err := postgres.QueryAll[row](ctx, postgres.MustTx(tx), op, statement, scope.AcceptancePointID, scope.MerchantProfileID, scope.ExternalMerchantID, at.UTC())
	if err != nil {
		return nil, err
	}
	out := make([]model.PointActivationPlanSelection, 0, len(rows))
	for _, row := range rows {
		out = append(out, model.PointActivationPlanSelection{PlanID: row.PlanID, PlanVersionID: row.VersionID})
	}
	return out, nil
}
