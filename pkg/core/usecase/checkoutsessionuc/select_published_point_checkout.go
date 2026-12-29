package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SelectPublishedPointCheckout stores one exact Decision for the published
// Checkout generation. Repeated selection returns the stored offer without
// a new evaluation; a different kind cannot reuse that same decision.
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
	// Same stored choice replays without a Decision or re-evaluating current
	// policies. A lost response to a supersession may name its predecessor.
	same := stored.Session.DecisionID != nil && stored.SelectedPlan.IsValid() && stored.SelectedPlan.PlanVersionID == version
	if expectedGeneration != stored.Session.EvaluationGeneration && !(same && expectedGeneration+1 == stored.Session.EvaluationGeneration) {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}
	if !same {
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
		_, err = uc.CreatePreparedPointCheckoutDecision(ctx, review.Agreements, review.Annex, stored.Source, in.Subject, selected.CreditKind, selected.PointActivationPlanSelection)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
		}
		stored, err = uc.ownedPublishedPointBuyerSession(ctx, in)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: reload selected offer: %w", op, err)
		}
	}
	if stored.SelectedPlan.PlanVersionID != version || stored.Session.DecisionID == nil ||
		(stored.Session.EvaluationGeneration != expectedGeneration && stored.Session.EvaluationGeneration != expectedGeneration+1) {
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
