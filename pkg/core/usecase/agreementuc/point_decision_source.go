package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// BindPointCheckoutDecision records the evidence of an already evaluated
// Decision in the same transaction as its allocation. It cannot issue a credit
// decision, activate checkout, or send a payment to Financial Core.
func (uc *UseCase) BindPointCheckoutDecision(
	ctx context.Context,
	tx repo.Tx,
	checkout repo.CheckoutSessionPointTxQueryer,
	sources PointAnnexDraftSources,
	expected model.PointCheckoutSource,
	decisionID model.DecisionID,
) (model.PointCheckoutDecisionSource, error) {
	const op = "agreementuc.UseCase.BindPointCheckoutDecision"
	if decisionID.IsZero() {
		return model.PointCheckoutDecisionSource{}, cerr.InvalidArgument(fmt.Errorf("%s: decision ID is required", op))
	}

	evidence, err := uc.LockPointCheckoutEvidence(ctx, tx, checkout, sources, expected)
	if err != nil {
		return model.PointCheckoutDecisionSource{}, err
	}

	source := model.PointCheckoutDecisionSource{
		DecisionID: decisionID, Checkout: evidence.Offer.Source, PlanVersionID: evidence.Offer.PlanVersionID,
		MasterConsentCommandID: evidence.Legal.MasterConsentCommandID,
		AnnexConsentCommandID:  evidence.Legal.AnnexConsentCommandID,
	}
	err = checkout.BindPointCheckoutDecision(ctx, source)
	if err != nil {
		return model.PointCheckoutDecisionSource{}, fmt.Errorf("%s: %w", op, err)
	}

	err = checkout.AttachPointCheckoutDecision(ctx, source)
	if err != nil {
		return model.PointCheckoutDecisionSource{}, fmt.Errorf("%s: attach exact checkout decision: %w", op, err)
	}

	return source, nil
}
