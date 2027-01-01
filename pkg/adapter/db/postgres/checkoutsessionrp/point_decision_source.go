package checkoutsessionrp

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) BindPointCheckoutDecision(ctx context.Context, in model.PointCheckoutDecisionSource) error {
	const op = "checkoutsessionrp.BindPointCheckoutDecision"
	const statement = `
INSERT INTO checkout_point_decision_sources (
	decision_id, checkout_session_id, evaluation_generation, customer_id, merchant_profile_id,
	acceptance_point_id, payment_link_version_id, financing_plan_version_id,
	master_consent_command_id, annex_consent_command_id
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT (decision_id) DO NOTHING
RETURNING decision_id`

	// Avoid re-running the INSERT guard for an exact replay of an existing
	// obligation. The stored attribution is immutable and is authority here.
	previous, err := q.GetPointCheckoutDecisionSource(ctx, in.DecisionID)
	if err == nil {
		if previous != in {
			return cerr.IdempotencyConflict(fmt.Errorf("%s: decision source changed", op))
		}

		return nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return err
	}

	type decisionRow struct {
		ID model.DecisionID `db:"decision_id"`
	}

	_, err = postgres.QueryOne[decisionRow](
		ctx,
		q.Tx,
		op,
		statement,
		in.DecisionID,
		in.Checkout.SessionID,
		in.Checkout.EvaluationGeneration,
		in.Checkout.CustomerID,
		in.Checkout.MerchantProfileID,
		in.Checkout.AcceptancePointID,
		in.Checkout.PaymentLinkVersionID,
		in.PlanVersionID,
		in.MasterConsentCommandID,
		in.AnnexConsentCommandID,
	)
	return err
}

func (q txQueryer) GetPointCheckoutDecisionSource(ctx context.Context, id model.DecisionID) (model.PointCheckoutDecisionSource, error) {
	const op = "checkoutsessionrp.pointCheckoutDecisionSource"
	const statement = `
SELECT checkout_session_id AS id, evaluation_generation, customer_id,
	merchant_profile_id, acceptance_point_id AS merchant_acceptance_point_id, payment_link_version_id AS merchant_payment_link_id,
	financing_plan_version_id, master_consent_command_id, annex_consent_command_id
FROM checkout_point_decision_sources WHERE decision_id = $1`

	type row struct {
		pointOfferSourceRow
		PlanVersionID          model.FinancingPlanVersionID `db:"financing_plan_version_id"`
		MasterConsentCommandID uuid.UUID                    `db:"master_consent_command_id"`
		AnnexConsentCommandID  uuid.UUID                    `db:"annex_consent_command_id"`
	}

	stored, err := postgres.QueryOne[row](
		ctx,
		q.Tx,
		op,
		statement,
		id,
	)
	if err != nil {
		return model.PointCheckoutDecisionSource{}, err
	}

	return model.PointCheckoutDecisionSource{
		DecisionID: id, Checkout: stored.asPointCheckoutSource(), PlanVersionID: stored.PlanVersionID,
		MasterConsentCommandID: stored.MasterConsentCommandID, AnnexConsentCommandID: stored.AnnexConsentCommandID,
	}, nil
}
