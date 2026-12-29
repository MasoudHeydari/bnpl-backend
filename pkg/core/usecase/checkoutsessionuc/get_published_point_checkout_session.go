package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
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
		Receipt:                stored.Receipt,
		PointPlan:              stored.SelectedPlan,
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
	out.RetryPaymentAvailable = stored.RetryPaymentAvailable && stored.SourceUsable && stored.SelectedPlanUsable && financialConfigured
	canSelect := out.NewCommitmentAllowed && stored.Session.ContractID == nil
	if stored.Session.DecisionID != nil {
		offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
		if err != nil {
			return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: project stored offer: %w", op, err)
		}
		offer.PointPlan = stored.SelectedPlan
		out.Offer = &offer
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && stored.SelectedPlanUsable && offer.Outcome == ApprovedOfferOutcome &&
			(offer.OfferExpiresAt == nil || uc.clock.Now().UTC().Before(*offer.OfferExpiresAt))
	}
	if !sourceOpen || stored.FinancialClaim || stored.Session.ContractID != nil || sources.Preparation.Review.Agreements == nil {
		if stored.Session.DecisionID == nil {
			out.NewCommitmentAllowed = false
		}
		return out, nil
	}
	review := sources.Preparation.Review
	assessments, err := uc.evaluatePublishedPointCheckoutOptions(ctx, review.Agreements, review.Annex, stored.Source, in.Subject, stored.Plans)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: evaluate point plans: %w", op, err)
	}
	byPlan := make(map[model.FinancingPlanVersionID]decisionuc.PointCheckoutOptionAssessment, len(assessments))
	for _, assessment := range assessments {
		byPlan[assessment.Plan.PlanVersionID] = assessment
	}
	availableCount := 0
	for _, plan := range stored.Plans {
		assessment, ok := byPlan[plan.PlanVersionID]
		if !ok || assessment.Plan != plan.PointActivationPlanSelection {
			return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: exact assessment missing", op)
		}
		available := !assessment.TermsUnavailable && offerOutcome(assessment.Evaluation.Financing.Outcome) == ApprovedOfferOutcome
		option := CreditOption{CreditKind: plan.CreditKind, PointPlan: plan.PointActivationPlanSelection, PlanDisplayName: plan.Name, Available: available, PurchaseAllowed: available && canSelect, FinancingPlan: plan.Presentation(), InstallmentCount: plan.InstallmentCount}
		if !available {
			option.Reason = checkoutPreviewDenial(assessment.Evaluation.Financing.ReasonCodes)
		} else {
			availableCount++
			financed, upfront := assessment.Evaluation.Financing.FinancedAmountMinor, assessment.Evaluation.Financing.UpfrontAmountMinor
			option.PreviewFinancedAmountMinor = &financed
			option.PreviewDownPaymentAmountMinor = &upfront
		}
		out.CreditOptions = append(out.CreditOptions, option)
	}
	if stored.Session.DecisionID == nil {
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && availableCount > 0
	}
	return out, nil
}
