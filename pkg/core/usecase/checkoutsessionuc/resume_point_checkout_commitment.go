package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointCommitmentProgress describes durable local progress of the internal
// checkout. It contains no token, provider URL, risk data or payment authority.
type PointCommitmentProgress struct {
	DecisionID            model.DecisionID
	Outcome               model.DecisionOutcome
	ContractID            model.ContractID
	ContractStatus        model.ContractStatus
	SettlementDestination model.SettlementDestinationReference
}

// ResumePointCheckoutCommitment is a trusted internal confirmation boundary.
// A committed contract or denial can be recovered without contacting a
// provider. If preparation was interrupted before committing either outcome,
// use the existing verifiers and idempotent writers; do not dispatch payment.
func (uc *UseCase) ResumePointCheckoutCommitment(
	ctx context.Context,
	sources PointCommitmentSources,
	input PointCommitmentInput,
) (PointCommitmentProgress, error) {
	progress, err := uc.readPointCommitmentProgress(ctx, input)
	if err != nil {
		return PointCommitmentProgress{}, err
	}

	if progress.preparationComplete() {
		return progress, nil
	}

	_, prepareErr := uc.PreparePointCheckoutCommitment(ctx, sources, input)
	// A second worker may have committed between our read and a provider
	// failure. The exact durable result wins over that transient response.
	progress, readErr := uc.readPointCommitmentProgress(ctx, input)
	if readErr != nil {
		if prepareErr != nil {
			return PointCommitmentProgress{}, prepareErr
		}

		return PointCommitmentProgress{}, readErr
	}

	if progress.preparationComplete() {
		return progress, nil
	}

	if prepareErr != nil {
		return PointCommitmentProgress{}, prepareErr
	}

	return PointCommitmentProgress{}, cerr.InternalError(
		fmt.Errorf("checkoutsessionuc.UseCase.ResumePointCheckoutCommitment: local preparation finished without durable progress"),
	)
}

func (p PointCommitmentProgress) preparationComplete() bool {
	return p.Outcome == model.DeniedDecisionOutcome || !p.ContractID.IsZero()
}

func (uc *UseCase) readPointCommitmentProgress(
	ctx context.Context,
	input PointCommitmentInput,
) (PointCommitmentProgress, error) {
	const op = "checkoutsessionuc.UseCase.readPointCommitmentProgress"

	if err := validatePointCommitmentInput(input); err != nil {
		return PointCommitmentProgress{}, err
	}

	var progress PointCommitmentProgress
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			result, err := uc.readPointCommitmentProgressTx(ctx, tx, input)
			if err != nil {
				return err
			}

			progress = result
			return nil
		})
	})
	if err != nil {
		return PointCommitmentProgress{}, fmt.Errorf("%s: %w", op, err)
	}

	return progress, nil
}

func (uc *UseCase) readPointCommitmentProgressTx(
	ctx context.Context,
	tx repo.Tx,
	input PointCommitmentInput,
) (PointCommitmentProgress, error) {
	const op = "checkoutsessionuc.UseCase.readPointCommitmentProgressTx"

	// Match the existing point writer's buyer-before-checkout lock order.
	profilesQ := uc.customerProfile.Tx(tx)
	buyer, err := profilesQ.LockByExternalSubjectID(ctx, input.Subject)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return PointCommitmentProgress{}, err
	}

	if err != nil || buyer.ID != input.Checkout.CustomerID || buyer.ExternalSubjectID != input.Subject {
		return PointCommitmentProgress{}, cerr.ResourceNotFound(fmt.Errorf("%s: checkout not found for this subject", op))
	}

	sessionsQ := uc.checkoutSession.Tx(tx)
	pointQ, ok := sessionsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return PointCommitmentProgress{}, cerr.InternalError(fmt.Errorf("%s: point checkout storage unavailable", op))
	}

	binding, err := pointQ.ReadPointCheckoutCommitment(ctx, input.Checkout)
	if err != nil {
		return PointCommitmentProgress{}, err
	}

	if binding.DecisionID == nil {
		return PointCommitmentProgress{}, nil
	}

	allocationsQ := uc.checkoutDecisionAllocation.Tx(tx)
	allocation, err := allocationsQ.GetByDecisionID(ctx, *binding.DecisionID)
	if err != nil {
		return PointCommitmentProgress{}, err
	}

	if allocation.CreditKind != input.Kind || (input.Selection.IsValid() && allocation.FinancingPlanVersionID != input.Selection.PlanVersionID) {
		return PointCommitmentProgress{}, paymentLinkCheckoutConflictError(fmt.Errorf("%s: credit kind or exact plan differs from recorded checkout", op))
	}

	decisionsQ := uc.decisionRepo.Tx(tx)
	decision, err := decisionsQ.GetByID(ctx, *binding.DecisionID)
	if err != nil {
		return PointCommitmentProgress{}, err
	}

	progress := PointCommitmentProgress{DecisionID: decision.ID, Outcome: decision.Outcome}
	if binding.ContractID == nil {
		return progress, nil
	}

	contractsQ := uc.contract.Tx(tx)
	contract, err := contractsQ.GetByID(ctx, *binding.ContractID)
	if err != nil {
		return PointCommitmentProgress{}, err
	}

	if contract.PointCheckoutSessionID == nil || *contract.PointCheckoutSessionID != input.Checkout.SessionID ||
		contract.DecisionID != *binding.DecisionID || contract.CustomerID != buyer.ID ||
		contract.MerchantProfileID != input.Checkout.MerchantProfileID || contract.MerchantOutletID != nil ||
		contract.PurchaseChannel != model.PaymentLinkPurchaseChannel || contract.CreditKind != input.Kind ||
		contract.FinancingPlanVersionID != allocation.FinancingPlanVersionID ||
		(decision.Outcome != model.ApprovedDecisionOutcome && decision.Outcome != model.ConditionalDecisionOutcome) {
		return PointCommitmentProgress{}, cerr.InternalError(fmt.Errorf("%s: inconsistent durable point checkout commitment", op))
	}

	destination := binding.SettlementDestination()
	if !destination.IsValid() {
		return PointCommitmentProgress{}, cerr.InternalError(fmt.Errorf("%s: missing durable point settlement destination", op))
	}

	progress.ContractID, progress.ContractStatus = contract.ID, contract.Status
	progress.SettlementDestination = destination

	return progress, nil
}

func validatePointCommitmentInput(input PointCommitmentInput) error {
	if input.Subject.IsZero() || !input.Kind.IsValid() || input.Checkout.SessionID.IsZero() ||
		input.Checkout.CustomerID.IsZero() || input.Checkout.EvaluationGeneration <= 0 ||
		input.Checkout.AcceptancePointID.IsZero() || input.Checkout.PaymentLinkVersionID.IsZero() ||
		input.Checkout.MerchantProfileID.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("exact subject, source and credit kind are required"))
	}

	return nil
}
