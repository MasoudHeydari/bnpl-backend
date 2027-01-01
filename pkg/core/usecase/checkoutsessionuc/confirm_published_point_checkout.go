package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

type pointConfirmationReader interface {
	ReadPointFinancialConfirmation(context.Context, repo.Tx, model.PointCheckoutSource, model.ExternalSubjectID) (model.PointCheckoutFinancialConfirmation, error)
}

// PointConfirmationInput is internal wiring data derived from the exact
// published link and authenticated buyer, not a public request DTO.
type PointConfirmationInput struct {
	Commitment          PointCommitmentInput
	ActivationRevision  int64
	CommandID           uuid.UUID
	expectedPredecessor *model.PaymentAttemptID
	initialOnly         bool
	sepRetry            *commandreceipt.CheckoutSepRetrySelection
}

type PointConfirmationOutput struct {
	Outcome     model.DecisionOutcome
	Fulfillment *contractuc.CreateContractOutput
}

// ConfirmPublishedPointCheckout preserves the original claim on retry. Only a
// new claim needs fresh Customer, Merchant and FC readiness observations.
// Fulfillment is called outside the transaction using the persisted claim.
func (uc *UseCase) ConfirmPublishedPointCheckout(
	ctx context.Context,
	sources PointCommitmentSources,
	input PointConfirmationInput,
) (PointConfirmationOutput, error) {
	const op = "checkoutsessionuc.UseCase.ConfirmPublishedPointCheckout"
	if input.ActivationRevision <= 0 || input.CommandID == uuid.Nil {
		return PointConfirmationOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: publication revision and command are required", op))
	}

	if sources.Contracts == nil {
		return PointConfirmationOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: contracts are not configured", op))
	}

	read, ok := uc.checkoutSession.(pointConfirmationReader)
	if !ok {
		return PointConfirmationOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: confirmation storage is not configured", op))
	}

	progress, claim, err := uc.readPointConfirmation(ctx, read, input)
	if err != nil {
		return PointConfirmationOutput{}, err
	}

	if progress.Outcome == model.DeniedDecisionOutcome {
		return PointConfirmationOutput{Outcome: progress.Outcome}, nil
	}

	if claim != nil && input.initialOnly && claim.CommandID != input.CommandID {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: initial confirmation has a different command", op))
	}

	if input.sepRetry != nil && (claim == nil || claim.CommandID == input.CommandID || input.initialOnly) {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: SEP requires an existing checkout and a distinct instruction", op))
	}

	if claim == nil {
		if !input.Commitment.Selection.IsValid() {
			return PointConfirmationOutput{}, checkoutOfferNotReadyError(fmt.Errorf("%s: exact selected plan is required", op))
		}
		if sources.RequireNewConfirmation == nil {
			return PointConfirmationOutput{}, pointCheckoutNotReadyError(fmt.Errorf("%s: financial confirmation gate is not configured", op))
		}

		if err := sources.RequireNewConfirmation(); err != nil {
			return PointConfirmationOutput{}, pointCheckoutNotReadyError(err)
		}

		preparation := sources.Preparation
		if preparation.Review.Agreements == nil || preparation.Review.ReadChannel == nil ||
			preparation.ReadSettlementDestination == nil || preparation.Settlement == nil {
			return PointConfirmationOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: confirmation evidence readers are not configured", op))
		}

		decision, evalErr := uc.CreatePreparedPointCheckoutDecision(
			ctx,
			preparation.Review.Agreements,
			preparation.Review.Annex,
			input.Commitment.Checkout,
			input.Commitment.Subject,
			input.Commitment.Kind,
			input.Commitment.Selection,
		)
		var prepareErr error

		switch {
		case evalErr != nil:
			prepareErr = evalErr

		case decision.Decision.Outcome != model.DeniedDecisionOutcome:
			_, prepareErr = sources.Contracts.PreparePointCheckoutForConfirmation(
				ctx,
				preparation,
				contractuc.PointContractReviewInput{
					Checkout: input.Commitment.Checkout, Subject: input.Commitment.Subject, DecisionID: decision.Decision.ID,
				},
				input.ActivationRevision,
				input.CommandID,
			)
		}

		// During an external read another confirmer can finish the exact
		// command. Re-read the commit even when preparation or evaluation
		// failed; never discard an already committed claim on that basis.
		progress, claim, err = uc.readPointConfirmation(ctx, read, input)
		if err != nil {
			return PointConfirmationOutput{}, err
		}

		if claim == nil {
			if progress.Outcome == model.DeniedDecisionOutcome {
				return PointConfirmationOutput{Outcome: progress.Outcome}, nil
			}

			if prepareErr != nil {
				return PointConfirmationOutput{}, prepareErr
			}

			return PointConfirmationOutput{}, cerr.InternalError(fmt.Errorf("%s: confirmation was not persisted", op))
		}

		// A request that began before the financial claim existed cannot
		// silently become a replacement of another initial command.
		if claim.CommandID != input.CommandID {
			return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: initial confirmation has a different command", op))
		}
	}

	var fulfilled contractuc.CreateContractOutput
	if input.sepRetry != nil {
		fulfilled, err = sources.Contracts.RetryPointCheckoutSEP(ctx, sources.Preparation, *claim, input.CommandID, *input.sepRetry, sources.RequireNewConfirmation)
	} else if matchesPointConfirmationReplay(*claim, input, progress) {
		fulfilled, err = sources.Contracts.SubmitPointCheckoutConfirmation(ctx, *claim)
	} else {
		fulfilled, err = sources.Contracts.RetryPointCheckoutConfirmation(
			ctx,
			sources.Preparation,
			*claim,
			input.CommandID,
			input.expectedPredecessor,
			sources.RequireNewConfirmation,
		)
	}
	if errors.Is(err, commandreceipt.ErrExecutionInProgress) {
		return PointConfirmationOutput{}, checkoutConfirmationInProgressError(err)
	}

	if err != nil {
		return PointConfirmationOutput{}, err
	}

	return PointConfirmationOutput{Outcome: progress.Outcome, Fulfillment: &fulfilled}, nil
}

func (uc *UseCase) readPointConfirmation(
	ctx context.Context,
	reader pointConfirmationReader,
	input PointConfirmationInput,
) (PointCommitmentProgress, *model.PointCheckoutFinancialConfirmation, error) {
	var (
		progress PointCommitmentProgress
		claim    *model.PointCheckoutFinancialConfirmation
	)
	request := input.Commitment
	if err := validatePointCommitmentInput(request); err != nil {
		return progress, nil, err
	}

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			progress, err = uc.readPointCommitmentProgressTx(ctx, tx, request)
			if err != nil || progress.ContractID.IsZero() {
				return err
			}

			found, err := reader.ReadPointFinancialConfirmation(ctx, tx, request.Checkout, request.Subject)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			if err != nil {
				return err
			}

			if !matchesPointConfirmationIdentity(found, input, progress) {
				return cerr.Conflict(fmt.Errorf("point checkout already has a different financial confirmation"))
			}

			claim = &found

			return nil
		})
	})

	return progress, claim, err
}

func matchesPointConfirmationReplay(
	found model.PointCheckoutFinancialConfirmation,
	input PointConfirmationInput,
	progress PointCommitmentProgress,
) bool {
	return found.CommandID == input.CommandID && matchesPointConfirmationIdentity(found, input, progress)
}

func matchesPointConfirmationIdentity(found model.PointCheckoutFinancialConfirmation, input PointConfirmationInput, progress PointCommitmentProgress) bool {
	return found.ActivationRevision == input.ActivationRevision &&
		found.Source == input.Commitment.Checkout &&
		found.BuyerSubjectID == input.Commitment.Subject &&
		found.ContractID == progress.ContractID &&
		found.DecisionID == progress.DecisionID &&
		!found.ClaimedAt.IsZero() &&
		found.Destination.IsValid() &&
		found.Destination.ID == progress.SettlementDestination.ID &&
		found.Destination.Version == progress.SettlementDestination.Version &&
		found.Destination.ObservedAt.Equal(progress.SettlementDestination.ObservedAt)
}
