package checkoutsessionrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointFinancialConfirmationRow struct {
	pointOfferSourceRow
	BuyerSubjectID      model.ExternalSubjectID               `db:"buyer_subject_id"`
	ActivationRevision  int64                                 `db:"activation_revision"`
	DecisionID          model.DecisionID                      `db:"decision_id"`
	ContractID          model.ContractID                      `db:"contract_id"`
	DestinationID       model.ExternalSettlementDestinationID `db:"destination_id"`
	DestinationVersion  int64                                 `db:"destination_version"`
	DestinationObserved time.Time                             `db:"destination_observed_at"`
	CommandID           uuid.UUID                             `db:"command_id"`
	ClaimedAt           time.Time                             `db:"claimed_at"`
}

const pointFinancialConfirmationColumns = `checkout_session_id AS id, customer_id, evaluation_generation, merchant_profile_id,
	acceptance_point_id AS merchant_acceptance_point_id, payment_link_id AS merchant_payment_link_id,
	buyer_subject_id, activation_revision, decision_id, contract_id,
	destination_id, destination_version, destination_observed_at, command_id, claimed_at`

func (r pointFinancialConfirmationRow) asClaim() model.PointCheckoutFinancialConfirmation {
	return model.PointCheckoutFinancialConfirmation{
		Source: r.pointOfferSourceRow.asPointCheckoutSource(), BuyerSubjectID: r.BuyerSubjectID,
		ActivationRevision: r.ActivationRevision, DecisionID: r.DecisionID, ContractID: r.ContractID,
		Destination: model.SettlementDestinationReference{
			ID: r.DestinationID, Version: r.DestinationVersion, ObservedAt: r.DestinationObserved.UTC(),
		},
		CommandID: r.CommandID, ClaimedAt: r.ClaimedAt.UTC(),
	}
}

// ClaimPointFinancialConfirmation records a new and exact pending claim. The
// database validates the current published source and sets ClaimedAt. A
// repeated command or a second claim for the checkout must read the winner by
// its exact scope; this method never replaces or renews old authority.
func (*Repo) ClaimPointFinancialConfirmation(
	ctx context.Context,
	tx repo.Tx,
	claim model.PointCheckoutFinancialConfirmation,
) (model.PointCheckoutFinancialConfirmation, error) {
	const op = "checkoutsessionrp.ClaimPointFinancialConfirmation"
	const statement = `
INSERT INTO point_checkout_financial_confirmations (
	checkout_session_id, customer_id, evaluation_generation, merchant_profile_id, acceptance_point_id,
	payment_link_id, buyer_subject_id, activation_revision, decision_id, contract_id,
	destination_id, destination_version, destination_observed_at, command_id
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
RETURNING ` + pointFinancialConfirmationColumns

	row, err := postgres.QueryOne[pointFinancialConfirmationRow](
		ctx,
		postgres.MustTx(tx),
		op,
		statement,
		claim.Source.SessionID,
		claim.Source.CustomerID,
		claim.Source.EvaluationGeneration,
		claim.Source.MerchantProfileID,
		claim.Source.AcceptancePointID,
		claim.Source.PaymentLinkVersionID,
		claim.BuyerSubjectID,
		claim.ActivationRevision,
		claim.DecisionID,
		claim.ContractID,
		claim.Destination.ID,
		claim.Destination.Version,
		claim.Destination.ObservedAt.UTC(),
		claim.CommandID,
	)
	if err != nil {
		return model.PointCheckoutFinancialConfirmation{}, err
	}

	return row.asClaim(), nil
}

// ReadPointFinancialConfirmation is intentionally historical. It only returns
// the exact attributed checkout and buyer's claim, even after expiry,
// revocation or suspension; it does not authorize creating a new claim.
func (*Repo) ReadPointFinancialConfirmation(
	ctx context.Context,
	tx repo.Tx,
	source model.PointCheckoutSource,
	buyerSubjectID model.ExternalSubjectID,
) (model.PointCheckoutFinancialConfirmation, error) {
	const op = "checkoutsessionrp.ReadPointFinancialConfirmation"
	const statement = `SELECT ` + pointFinancialConfirmationColumns + `
FROM point_checkout_financial_confirmations
WHERE checkout_session_id = $1 AND customer_id = $2 AND evaluation_generation = $3
	AND merchant_profile_id = $4 AND acceptance_point_id = $5 AND payment_link_id = $6 AND buyer_subject_id = $7`

	row, err := postgres.QueryOne[pointFinancialConfirmationRow](
		ctx,
		postgres.MustTx(tx),
		op,
		statement,
		source.SessionID,
		source.CustomerID,
		source.EvaluationGeneration,
		source.MerchantProfileID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
		buyerSubjectID,
	)
	if err != nil {
		return model.PointCheckoutFinancialConfirmation{}, err
	}

	return row.asClaim(), nil
}

// ReadPointFinancialConfirmationByContract resolves the stored claim for an
// already identified contract in an internal recovery or entitlement path.
// It must not be used as buyer authorization or as a live eligibility check.
func (*Repo) ReadPointFinancialConfirmationByContract(
	ctx context.Context,
	conn repo.Conn,
	contractID model.ContractID,
) (model.PointCheckoutFinancialConfirmation, error) {
	const op = "checkoutsessionrp.ReadPointFinancialConfirmationByContract"
	const statement = `SELECT ` + pointFinancialConfirmationColumns + `
FROM point_checkout_financial_confirmations
WHERE contract_id = $1`

	row, err := postgres.QueryOne[pointFinancialConfirmationRow](
		ctx,
		postgres.MustConn(conn),
		op,
		statement,
		contractID,
	)
	if err != nil {
		return model.PointCheckoutFinancialConfirmation{}, err
	}

	return row.asClaim(), nil
}
