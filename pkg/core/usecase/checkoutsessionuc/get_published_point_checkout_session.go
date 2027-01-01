package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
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
	if out.PaymentActionAttemptID != nil {
		blocked, err := uc.contractUC.CheckoutSepActionBlocked(ctx, nil, *out.PaymentActionAttemptID)
		if err != nil {
			return GetPaymentLinkSessionOutput{}, err
		}
		if blocked {
			out.PaymentActionAttemptID = nil
		}
	}

	sourceOpen := stored.Session.Status == model.OpenCheckoutSessionStatus
	financialConfigured := sources.RequireNewConfirmation != nil && sources.RequireNewConfirmation() == nil
	out.NewCommitmentAllowed = sourceOpen && !stored.FinancialClaim && stored.Session.ContractID == nil && stored.SourceUsable && financialConfigured
	out.RetryPaymentAvailable = stored.RetryPaymentAvailable && stored.SourceUsable && stored.SelectedPlanUsable && financialConfigured
	paymentActionAllowed := sourceOpen || stored.Session.Status == model.ProcessingCheckoutSessionStatus
	// Historical financial status remains visible after the session completes.
	if stored.Session.ContractID != nil && stored.CurrentPaymentAttemptID != nil {
		contract, attempt, required, err := uc.loadCheckoutPaymentContext(ctx, stored.Session)
		if err != nil {
			return GetPaymentLinkSessionOutput{}, err
		}
		if required && attempt != nil && attempt.ID == *stored.CurrentPaymentAttemptID {
			out.ReplacementCreated = checkoutSepReplacementCreated(*attempt)
			out.Payment = paymentview.Checkout(contract.ID, *attempt)
			if paymentActionAllowed && stored.SourceUsable && stored.SelectedPlanUsable && financialConfigured {
				out.SepRetryPredecessor, err = uc.checkoutSepDisclosureCandidate(ctx, contract, *attempt, uc.clock.Now().UTC())
				if err != nil {
					return GetPaymentLinkSessionOutput{}, err
				}
			}
		}
	}
	canSelect := out.NewCommitmentAllowed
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
		// Without a current review, no new commitment is authorized. Historical
		// Offer, payment action and recovery observations remain available.
		out.NewCommitmentAllowed = false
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
	selectedAvailable := false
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
			if plan.PointActivationPlanSelection == stored.SelectedPlan {
				selectedAvailable = true
			}

			financed, upfront := assessment.Evaluation.Financing.FinancedAmountMinor, assessment.Evaluation.Financing.UpfrontAmountMinor
			option.PreviewFinancedAmountMinor = &financed
			option.PreviewDownPaymentAmountMinor = &upfront
		}
		out.CreditOptions = append(out.CreditOptions, option)
	}
	if stored.Session.DecisionID == nil {
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && availableCount > 0
	} else {
		// An offer is immutable history, not authority to commit against a
		// currently denied or unavailable exact plan. A healthy sibling may
		// still be selected, but it cannot authorize this stored decision.
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && selectedAvailable
	}

	return out, nil
}
