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
	if subject.IsZero() {
		return decisionuc.CreateOutput{}, extcustomer.VerifiedEvidenceRequired()
	}

	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, subject)
	if err != nil {
		return decisionuc.CreateOutput{}, err
	}

	var chosen model.PointActivationPlanSelection
	if len(selection) == 1 {
		chosen = selection[0]
	}
	return uc.decision.CreatePreparedPointCheckoutDecision(
		ctx,
		decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex},
		decisionuc.PointEvaluationInput{Source: source, Subject: subject, Verified: verified, Kind: kind, Selection: chosen},
	)
}
