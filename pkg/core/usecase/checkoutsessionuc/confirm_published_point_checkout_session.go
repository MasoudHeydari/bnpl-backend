package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ConfirmPublishedPointCheckoutSession passes only server-loaded source,
// publication revision and selected credit kind to the financial operation.
func (uc *UseCase) ConfirmPublishedPointCheckoutSession(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
	kind model.CreditKind,
	expectedGeneration int,
	command uuid.UUID,
) (PointConfirmationOutput, error) {
	const op = "checkoutsessionuc.UseCase.ConfirmPublishedPointCheckoutSession"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return PointConfirmationOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if expectedGeneration <= 0 || expectedGeneration != stored.Session.EvaluationGeneration {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	selected := stored.Session.SelectedCreditKind
	if stored.Session.DecisionID == nil || !selected.IsValid() || !stored.SelectedPlan.IsValid() || (kind != "" && kind != selected) {
		return PointConfirmationOutput{}, checkoutOfferNotReadyError(fmt.Errorf("%s: exact stored checkout offer is required", op))
	}

	// Do not use current liveness as a condition to recover a prior claim.
	if !stored.FinancialClaim && (stored.Session.Status != model.OpenCheckoutSessionStatus || !stored.SelectedPlanUsable) {
		return PointConfirmationOutput{}, newCheckoutNotAllowedError(fmt.Errorf("%s: source inactive or expired", op))
	}

	// The HTTP classifier may already have observed predecessor A before this
	// re-read. Retain that observation; selecting the new current attempt here
	// would silently retarget an overlapping command when B has since failed.
	observation := in.ConfirmationObservation
	if observation == nil {
		observation = &PointConfirmationObservation{
			SessionID:        stored.Session.ID,
			FinancialClaim:   stored.FinancialClaim,
			CurrentAttemptID: stored.CurrentPaymentAttemptID,
		}
	}

	if observation.SessionID != stored.Session.ID {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: confirmation observation belongs to another checkout", op))
	}

	// An existing claim with no observed attempt uses a zero-ID fence, not
	// permission to select an attempt that appeared later in this request.
	expectedPredecessor := observation.CurrentAttemptID
	if observation.FinancialClaim && expectedPredecessor == nil {
		expectedPredecessor = new(model.PaymentAttemptID)
	}

	return uc.ConfirmPublishedPointCheckout(ctx, sources, PointConfirmationInput{
		Commitment:         PointCommitmentInput{Checkout: stored.Source, Subject: in.Subject, Kind: selected, Selection: stored.SelectedPlan},
		ActivationRevision: stored.ActivationRevision, CommandID: command,
		expectedPredecessor: expectedPredecessor,
		initialOnly:         !observation.FinancialClaim,
		sepRetry:            in.SepRetry,
	})
}
