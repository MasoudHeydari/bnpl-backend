package checkoutsessionuc

import (
	"context"

	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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
) (decisionuc.PointEvaluation, error) {
	if subject.IsZero() {
		return decisionuc.PointEvaluation{}, extcustomer.VerifiedEvidenceRequired()
	}

	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, subject)
	if err != nil {
		return decisionuc.PointEvaluation{}, err
	}

	return uc.decision.EvaluatePreparedPointCheckout(
		ctx,
		decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex},
		decisionuc.PointEvaluationInput{Source: source, Subject: subject, Verified: verified, Kind: kind},
	)
}

// CreatePreparedPointCheckoutDecision uses fresh Customer evidence to record
// the outcome of the prepared Checkout. It does not enter confirmation.
func (uc *UseCase) CreatePreparedPointCheckoutDecision(
	ctx context.Context,
	agreements *agreementuc.UseCase,
	annex agreementuc.PointAnnexDraftSources,
	source model.PointCheckoutSource,
	subject model.ExternalSubjectID,
	kind model.CreditKind,
) (decisionuc.CreateOutput, error) {
	if subject.IsZero() {
		return decisionuc.CreateOutput{}, extcustomer.VerifiedEvidenceRequired()
	}

	verified, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, subject)
	if err != nil {
		return decisionuc.CreateOutput{}, err
	}

	return uc.decision.CreatePreparedPointCheckoutDecision(
		ctx,
		decisionuc.PointEvaluationSources{Checkout: uc.checkoutSession, Agreements: agreements, Annex: annex},
		decisionuc.PointEvaluationInput{Source: source, Subject: subject, Verified: verified, Kind: kind},
	)
}
