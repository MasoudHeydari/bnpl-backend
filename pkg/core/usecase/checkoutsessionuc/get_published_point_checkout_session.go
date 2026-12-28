package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GetPublishedPointCheckoutSession reads the authenticated buyer's session.
// A revoked or suspended source never erases an offer or financial result.
func (uc *UseCase) GetPublishedPointCheckoutSession(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
) (GetPaymentLinkSessionOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetPublishedPointCheckoutSession"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	out := GetPaymentLinkSessionOutput{
		Session:                stored.Session,
		CreditOptions:          []CreditOption{},
		PaymentActionAttemptID: stored.PaymentActionAttemptID,
		PointConfirmationObservation: &PointConfirmationObservation{
			SessionID:        stored.Session.ID,
			FinancialClaim:   stored.FinancialClaim,
			CurrentAttemptID: stored.CurrentPaymentAttemptID,
		},
	}
	sourceOpen := stored.Session.Status == model.OpenCheckoutSessionStatus
	financialConfigured := sources.RequireNewConfirmation != nil && sources.RequireNewConfirmation() == nil
	out.NewCommitmentAllowed = sourceOpen && !stored.FinancialClaim && stored.SourceUsable && financialConfigured
	out.RetryPaymentAvailable = stored.RetryPaymentAvailable && stored.SourceUsable && financialConfigured
	if stored.Session.DecisionID != nil {
		offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
		if err != nil {
			return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: project stored offer: %w", op, err)
		}

		out.Offer = &offer
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && offer.Outcome == ApprovedOfferOutcome &&
			(offer.OfferExpiresAt == nil || uc.clock.Now().UTC().Before(*offer.OfferExpiresAt))

		return out, nil
	}

	if !sourceOpen || sources.Preparation.Review.Agreements == nil {
		out.NewCommitmentAllowed = false
		return out, nil
	}

	review := sources.Preparation.Review
	assessment, err := uc.EvaluatePreparedPointCheckout(
		ctx,
		review.Agreements,
		review.Annex,
		stored.Source,
		in.Subject,
		stored.PlanKind,
	)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: preview exact point plan: %w", op, err)
	}

	available := offerOutcome(assessment.Financing.Outcome) == ApprovedOfferOutcome
	option := CreditOption{
		CreditKind: stored.PlanKind, Available: available, PurchaseAllowed: available && out.NewCommitmentAllowed,
		FinancingPlan: stored.Plan, InstallmentCount: stored.Plan.InstallmentCount,
	}
	if !available {
		option.Reason = checkoutPreviewDenial(assessment.Financing.ReasonCodes)
	}

	out.CreditOptions = append(out.CreditOptions, option)

	return out, nil
}
