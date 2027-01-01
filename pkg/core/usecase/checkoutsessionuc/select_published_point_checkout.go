package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// SelectPublishedPointCheckout stores one exact Decision for the published
// Checkout generation. A command replay names the consumed generation; a
// fresh explicit selection names the current generation and may re-evaluate
// the same exact plan without modifying its historical Decision.
func (uc *UseCase) SelectPublishedPointCheckout(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
	version model.FinancingPlanVersionID,
	expectedGeneration int,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectPublishedPointCheckout"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if version.IsZero() {
		return SelectSelectionOutput{}, cerr.InvalidArgument(model.ErrPointTermsNotCovered)
	}

	if expectedGeneration <= 0 {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	// Every successful explicit selection consumes the observed generation.
	// Only the exact predecessor generation plus the same version is a replay.
	// Naming the current generation is a fresh command, not a retry of the
	// previous request, even if the buyer chooses the same version again.
	same := stored.Session.DecisionID != nil && stored.SelectedPlan.IsValid() && stored.SelectedPlan.PlanVersionID == version
	replay := same && expectedGeneration == stored.Session.EvaluationGeneration-1
	if expectedGeneration != stored.Session.EvaluationGeneration && !replay {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	if !replay {
		if stored.Session.Status != model.OpenCheckoutSessionStatus || stored.FinancialClaim || stored.Session.ContractID != nil {
			return SelectSelectionOutput{}, newCheckoutNotAllowedError(fmt.Errorf("%s: checkout selection can no longer change", op))
		}

		var selected repo.PointBuyerPlan
		for _, plan := range stored.Plans {
			if plan.PlanVersionID == version {
				selected = plan
				break
			}
		}

		if !selected.IsValid() || !selected.CreditKind.IsValid() {
			return SelectSelectionOutput{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		review := sources.Preparation.Review
		if review.Agreements == nil {
			return SelectSelectionOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point review not configured", op))
		}

		_, err = uc.createPreparedPointCheckoutDecision(
			ctx,
			review.Agreements,
			review.Annex,
			decisionuc.PointEvaluationInput{
				Source: stored.Source, Subject: in.Subject, Kind: selected.CreditKind,
				Selection: selected.PointActivationPlanSelection, ExplicitSelection: true,
			},
		)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
		}

		stored, err = uc.ownedPublishedPointBuyerSession(ctx, in)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: reload selected offer: %w", op, err)
		}
	}

	if stored.SelectedPlan.PlanVersionID != version || stored.Session.DecisionID == nil ||
		stored.Session.EvaluationGeneration-1 != expectedGeneration {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: stored checkout selection differs", op))
	}

	offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	offer.PointPlan = stored.SelectedPlan
	return SelectSelectionOutput{
		Session: stored.Session, Offer: offer, EvaluationGeneration: stored.Session.EvaluationGeneration, PointPlan: stored.SelectedPlan,
	}, nil
}
