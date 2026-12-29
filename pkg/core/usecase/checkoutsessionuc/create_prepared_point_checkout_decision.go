package checkoutsessionuc

import (
	"context"

	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// CreatePreparedPointCheckoutDecision uses fresh Customer evidence to record
// the outcome of the prepared Checkout. It does not enter confirmation.
func (uc *UseCase) CreatePreparedPointCheckoutDecision(
	ctx context.Context,
	agreements *agreementuc.UseCase,
	annex agreementuc.PointAnnexDraftSources,
	source model.PointCheckoutSource,
	subject model.ExternalSubjectID,
	kind model.CreditKind,
	selection ...model.PointActivationPlanSelection,
) (decisionuc.CreateOutput, error) {
	var chosen model.PointActivationPlanSelection
	if len(selection) == 1 {
		chosen = selection[0]
	}

	return uc.createPreparedPointCheckoutDecision(
		ctx,
		agreements,
		annex,
		decisionuc.PointEvaluationInput{Source: source, Subject: subject, Kind: kind, Selection: chosen},
	)
}

func (uc *UseCase) createPreparedPointCheckoutDecision(
	ctx context.Context,
	agreements *agreementuc.UseCase,
	annex agreementuc.PointAnnexDraftSources,
	input decisionuc.PointEvaluationInput,
) (decisionuc.CreateOutput, error) {
	if input.Subject.IsZero() {
		return decisionuc.CreateOutput{}, extcustomer.VerifiedEvidenceRequired()
	}

	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, input.Subject)
	if err != nil {
		return decisionuc.CreateOutput{}, err
	}

	input.Verified = verified
	return uc.decision.CreatePreparedPointCheckoutDecision(
		ctx,
		decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex},
		input,
	)
}
