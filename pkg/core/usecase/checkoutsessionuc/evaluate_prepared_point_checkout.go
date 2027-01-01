package checkoutsessionuc

import (
	"context"

	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// EvaluatePreparedPointCheckout reads fresh Customer evidence before locking
// the prepared checkout. This internal path returns an assessment only; it
// writes no Decision and does not authorize a payment.
func (uc *UseCase) EvaluatePreparedPointCheckout(
	ctx context.Context,
	agreements *agreementuc.UseCase,
	annex agreementuc.PointAnnexDraftSources,
	source model.PointCheckoutSource,
	subject model.ExternalSubjectID,
	kind model.CreditKind,
	selection ...model.PointActivationPlanSelection,
) (decisionuc.PointEvaluation, error) {
	if subject.IsZero() {
		return decisionuc.PointEvaluation{}, extcustomer.VerifiedEvidenceRequired()
	}

	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, subject)
	if err != nil {
		return decisionuc.PointEvaluation{}, err
	}

	var chosen model.PointActivationPlanSelection
	if len(selection) == 1 {
		chosen = selection[0]
	}
	return uc.decision.EvaluatePreparedPointCheckout(
		ctx,
		decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex},
		decisionuc.PointEvaluationInput{Source: source, Subject: subject, Verified: verified, Kind: kind, Selection: chosen},
	)
}

// evaluatePublishedPointCheckoutOptions resolves customer evidence once and
// evaluates all live exact choices without creating offers or financial effects.
func (uc *UseCase) evaluatePublishedPointCheckoutOptions(ctx context.Context, agreements *agreementuc.UseCase, annex agreementuc.PointAnnexDraftSources, source model.PointCheckoutSource, subject model.ExternalSubjectID, plans []repo.PointBuyerPlan) ([]decisionuc.PointCheckoutOptionAssessment, error) {
	if len(plans) == 0 {
		return []decisionuc.PointCheckoutOptionAssessment{}, nil
	}
	if subject.IsZero() {
		return nil, extcustomer.VerifiedEvidenceRequired()
	}
	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, subject)
	if err != nil {
		return nil, err
	}

	inputs := make([]decisionuc.PointEvaluationInput, 0, len(plans))
	for _, plan := range plans {
		inputs = append(inputs, decisionuc.PointEvaluationInput{Source: source, Subject: subject, Verified: verified, Kind: plan.CreditKind, Selection: plan.PointActivationPlanSelection})
	}
	return uc.decision.EvaluatePointCheckoutOptions(ctx, decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex}, inputs)
}
