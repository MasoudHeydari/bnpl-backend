package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SelectPublishedPointCheckout stores one exact Decision for the published
// Checkout generation. Repeated selection returns the stored offer without
// a new evaluation; a different kind cannot reuse that same decision.
func (uc *UseCase) SelectPublishedPointCheckout(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
	kind model.CreditKind,
	expectedGeneration int,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectPublishedPointCheckout"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if !kind.IsValid() || kind != stored.PlanKind {
		return SelectSelectionOutput{}, validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	if expectedGeneration <= 0 || expectedGeneration != stored.Session.EvaluationGeneration {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	if stored.Session.DecisionID == nil {
		if stored.Session.Status != model.OpenCheckoutSessionStatus {
			return SelectSelectionOutput{}, newCheckoutNotAllowedError(fmt.Errorf("%s: source inactive or expired", op))
		}

		review := sources.Preparation.Review
		if review.Agreements == nil {
			return SelectSelectionOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point review not configured", op))
		}

		_, err = uc.CreatePreparedPointCheckoutDecision(
			ctx,
			review.Agreements,
			review.Annex,
			stored.Source,
			in.Subject,
			kind,
		)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
		}

		stored, err = uc.ownedPublishedPointBuyerSession(ctx, in)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: reload selected offer: %w", op, err)
		}
	}

	if stored.Session.EvaluationGeneration != expectedGeneration || stored.Session.SelectedCreditKind != kind {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: stored checkout selection differs", op))
	}

	offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	return SelectSelectionOutput{
		Session: stored.Session, Offer: offer, EvaluationGeneration: expectedGeneration,
	}, nil
}
