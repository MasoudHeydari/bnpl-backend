package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// PointCommitmentSources are supplied by internal checkout wiring. They are
// not request data or authority to dispatch a new operation to Financial Core.
type PointCommitmentSources struct {
	Contracts   *contractuc.UseCase
	Preparation contractuc.PointContractPreparationSources
	// RequireNewConfirmation checks runtime financial authority, not the state of a prior claim.
	RequireNewConfirmation func() error
}

type PointCommitmentInput struct {
	Checkout  model.PointCheckoutSource
	Subject   model.ExternalSubjectID
	Kind      model.CreditKind
	Selection model.PointActivationPlanSelection
}

type PointCommitmentOutput struct {
	Decision decisionuc.CreateOutput
	Prepared *contractuc.CreateContractOutput
}

// PreparePointCheckoutCommitment joins the existing credit and contract
// boundaries without accepting a Decision ID from the caller. A retry resolves
// the same checkout generation and cannot create a second contract. A denied
// Decision remains durable and is never passed to contract preparation. This
// method does not open a public checkout or send a payment.
func (uc *UseCase) PreparePointCheckoutCommitment(
	ctx context.Context,
	sources PointCommitmentSources,
	input PointCommitmentInput,
) (PointCommitmentOutput, error) {
	const op = "checkoutsessionuc.UseCase.PreparePointCheckoutCommitment"

	preparation := sources.Preparation
	if sources.Contracts == nil || preparation.Settlement == nil || preparation.ReadSettlementDestination == nil {
		return PointCommitmentOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point checkout financial admission is not configured", op))
	}

	if preparation.Review.ReadChannel == nil || preparation.Review.Agreements == nil {
		return PointCommitmentOutput{}, cerr.InternalError(fmt.Errorf("%s: point checkout review is not configured", op))
	}

	decision, err := uc.CreatePreparedPointCheckoutDecision(
		ctx,
		preparation.Review.Agreements,
		preparation.Review.Annex,
		input.Checkout,
		input.Subject,
		input.Kind,
		input.Selection,
	)
	if err != nil {
		return PointCommitmentOutput{}, fmt.Errorf("%s: resolve checkout decision: %w", op, err)
	}

	output := PointCommitmentOutput{Decision: decision}
	switch decision.Decision.Outcome {
	case model.DeniedDecisionOutcome:
		return output, nil

	case model.ApprovedDecisionOutcome, model.ConditionalDecisionOutcome:
		prepared, err := sources.Contracts.PreparePointCheckoutContract(
			ctx,
			preparation,
			contractuc.PointContractReviewInput{
				Checkout: input.Checkout, DecisionID: decision.Decision.ID, Subject: input.Subject,
			},
		)
		if err != nil {
			return PointCommitmentOutput{}, fmt.Errorf("%s: prepare checkout contract: %w", op, err)
		}

		output.Prepared = &prepared
		return output, nil

	default:
		return PointCommitmentOutput{}, cerr.InternalError(fmt.Errorf("%s: unexpected checkout decision outcome", op))
	}
}
