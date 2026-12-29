package checkoutsessionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.PointCheckoutPlanSelectionTxQueryer = txQueryer{}

func (q txQueryer) SupersedePointCheckoutSelection(ctx context.Context, s model.PointCheckoutSource, next model.FinancingPlanVersionID) (model.PointCheckoutSource, error) {
	const op = "checkoutsessionrp.txQueryer.SupersedePointCheckoutSelection"
	const statement = `UPDATE checkout_sessions SET decision_id=NULL,selected_credit_kind=NULL,
        selected_point_plan_id=NULL,selected_point_plan_version_id=NULL,evaluation_generation=evaluation_generation+1,updated_at=clock_timestamp()
    ` + exactPointSession + `
    AND status='open' AND expires_at>clock_timestamp() AND contract_id IS NULL AND confirmation_attempt_id IS NULL
    AND decision_id IS NOT NULL AND selected_point_plan_version_id IS NOT NULL AND selected_point_plan_version_id<>$7
    AND NOT EXISTS (SELECT 1 FROM point_checkout_financial_confirmations f WHERE f.checkout_session_id=$1)
    RETURNING evaluation_generation`
	type row struct {
		Generation int64 `db:"evaluation_generation"`
	}
	result, err := postgres.QueryOne[row](ctx, q.Tx, op, statement, s.SessionID, s.CustomerID, s.MerchantProfileID, s.AcceptancePointID, s.PaymentLinkVersionID, s.EvaluationGeneration, next)
	if err != nil {
		return model.PointCheckoutSource{}, err
	}
	s.EvaluationGeneration = result.Generation
	return s, nil
}
