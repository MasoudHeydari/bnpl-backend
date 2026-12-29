package checkoutsessionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.PointCheckoutPlanTxQueryer = txQueryer{}

type pointCheckoutPlanRow struct {
	PlanID    *model.FinancingPlanID        `db:"selected_point_plan_id"`
	VersionID *model.FinancingPlanVersionID `db:"selected_point_plan_version_id"`
}

// ReadPointCheckoutPlan reads only the explicit buyer plan stored on the exact session.
// An unselected session has no plan; no implicit link default is supplied.
func (q txQueryer) ReadPointCheckoutPlan(ctx context.Context, source model.PointCheckoutSource) (model.PointActivationPlanSelection, error) {
	const op = "checkoutsessionrp.txQueryer.ReadPointCheckoutPlan"
	const statement = `
SELECT s.selected_point_plan_id, s.selected_point_plan_version_id
FROM checkout_sessions s JOIN merchant_payment_links l ON l.id=s.merchant_payment_link_id
AND l.merchant_profile_id=s.merchant_profile_id AND l.merchant_acceptance_point_id=s.merchant_acceptance_point_id
WHERE s.id=$1 AND s.customer_id=$2 AND s.evaluation_generation=$3
AND s.merchant_profile_id=$4 AND s.merchant_acceptance_point_id=$5 AND l.id=$6`

	row, err := postgres.QueryOne[pointCheckoutPlanRow](
		ctx,
		q.Tx,
		op,
		statement,
		source.SessionID,
		source.CustomerID,
		source.EvaluationGeneration,
		source.MerchantProfileID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
	)
	if err != nil {
		return model.PointActivationPlanSelection{}, err
	}

	if row.PlanID == nil || row.VersionID == nil {
		return model.PointActivationPlanSelection{}, nil
	}

	return model.PointActivationPlanSelection{PlanID: *row.PlanID, PlanVersionID: *row.VersionID}, nil
}
