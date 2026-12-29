package checkoutsessionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointCheckoutLinkRow struct {
	ID model.CheckoutSessionID `db:"id"`
}

const exactPointSession = `
WHERE id = $1 AND customer_id = $2 AND merchant_profile_id = $3
	AND merchant_acceptance_point_id = $4 AND merchant_payment_link_id = $5
	AND evaluation_generation = $6
`

func (q txQueryer) AttachPointCheckoutDecision(ctx context.Context, binding model.PointCheckoutDecisionSource) error {
	const statement = `
UPDATE checkout_sessions SET decision_id = $7,
 selected_point_plan_id=(SELECT plan_id FROM financing_plan_versions WHERE id=$8),
 selected_point_plan_version_id=$8,
 selected_credit_kind=(SELECT credit_kind FROM checkout_decision_allocations WHERE decision_id=$7)
` + exactPointSession + `	AND status IN ('open', 'unavailable') AND (decision_id IS NULL OR decision_id = $7)
    AND EXISTS (SELECT 1 FROM checkout_point_decision_sources source WHERE source.decision_id=$7
        AND source.checkout_session_id=$1 AND source.evaluation_generation=$6 AND source.financing_plan_version_id=$8)
RETURNING id`

	s := binding.Checkout
	_, err := postgres.QueryOne[pointCheckoutLinkRow](
		ctx,
		q.Tx,
		"attach exact point checkout decision",
		statement,
		s.SessionID,
		s.CustomerID,
		s.MerchantProfileID,
		s.AcceptancePointID,
		s.PaymentLinkVersionID,
		s.EvaluationGeneration,
		binding.DecisionID,
		binding.PlanVersionID,
	)

	return err
}

// AttachPointCheckoutContract is called within the contract writer's transaction.
// It cannot open a public checkout or start a payment attempt.
func (q txQueryer) AttachPointCheckoutContract(
	ctx context.Context,
	s model.PointCheckoutSource,
	decision model.DecisionID,
	contract model.ContractID,
	destination model.SettlementDestinationReference,
) error {
	const statement = `
UPDATE checkout_sessions SET contract_id = $8, settlement_destination_id = $9,
 settlement_destination_version = $10, settlement_destination_observed_at = $11
` + exactPointSession + `	AND status IN ('open', 'unavailable') AND decision_id = $7 AND contract_id IS NULL
RETURNING id`

	_, err := postgres.QueryOne[pointCheckoutLinkRow](
		ctx,
		q.Tx,
		"attach exact point checkout contract",
		statement,
		s.SessionID,
		s.CustomerID,
		s.MerchantProfileID,
		s.AcceptancePointID,
		s.PaymentLinkVersionID,
		s.EvaluationGeneration,
		decision,
		contract,
		destination.ID,
		destination.Version,
		destination.ObservedAt,
	)

	return err
}

// LockBoundPointCheckoutDecision locks the exact current evaluation generation.
// An existing decision is an immutable historical result, not a new purchase.
func (q txQueryer) LockBoundPointCheckoutDecision(
	ctx context.Context,
	s model.PointCheckoutSource,
) (model.DecisionID, error) {
	const statement = "SELECT decision_id FROM checkout_sessions " + exactPointSession + " FOR UPDATE"

	type row struct {
		DecisionID *model.DecisionID `db:"decision_id"`
	}
	stored, err := postgres.QueryOne[row](
		ctx,
		q.Tx,
		"lock exact point checkout decision generation",
		statement,
		s.SessionID,
		s.CustomerID,
		s.MerchantProfileID,
		s.AcceptancePointID,
		s.PaymentLinkVersionID,
		s.EvaluationGeneration,
	)
	if err != nil {
		return model.DecisionID{}, err
	}

	if stored.DecisionID == nil {
		return model.DecisionID{}, nil
	}

	return *stored.DecisionID, nil
}

// ReadPointCheckoutCommitment locks the scoped internal checkout for a read of
// the historical decision and linked contract, irrespective of expiry.
func (q txQueryer) ReadPointCheckoutCommitment(
	ctx context.Context,
	source model.PointCheckoutSource,
) (repo.PointCheckoutCommitmentLink, error) {
	const statement = "SELECT decision_id, contract_id, settlement_destination_id, settlement_destination_version, " +
		"settlement_destination_observed_at FROM checkout_sessions " +
		exactPointSession + " AND origin = 'internal' AND confirmation_attempt_id IS NULL FOR UPDATE"

	return postgres.QueryOne[repo.PointCheckoutCommitmentLink](
		ctx,
		q.Tx,
		"read internal point checkout commitment",
		statement,
		source.SessionID,
		source.CustomerID,
		source.MerchantProfileID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
		source.EvaluationGeneration,
	)
}
