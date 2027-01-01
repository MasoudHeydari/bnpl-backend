package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointCheckoutPlanEvidence is an independently checked exact plan in one
// shared checkout observation. It grants no authority to create a Decision.
type PointCheckoutPlanEvidence struct {
	Evidence PointCheckoutEvidence
	Err      error
}

// LockPointCheckoutEvidenceForPlans takes the exact Checkout/Merchant fence
// once and loads commercial inputs for all selected plans in ordered sets.
// The single-plan commitment path keeps its original authoritative checks.
func (uc *UseCase) LockPointCheckoutEvidenceForPlans(
	ctx context.Context,
	tx repo.Tx,
	checkout repo.CheckoutSessionPointTxQueryer,
	sources PointAnnexDraftSources,
	expected model.PointCheckoutSource,
	selections []model.PointActivationPlanSelection,
) ([]PointCheckoutPlanEvidence, error) {
	const op = "agreementuc.UseCase.LockPointCheckoutEvidenceForPlans"
	results := make([]PointCheckoutPlanEvidence, len(selections))
	if len(selections) == 0 {
		return results, nil
	}
	if checkout == nil || sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return nil, cerr.InternalError(fmt.Errorf("%s: point checkout evidence sources are required", op))
	}
	source, err := checkout.LockPointOfferSource(ctx, expected)
	if err != nil {
		return nil, pointLegalReadError(op, "lock exact checkout source", err)
	}
	if source != expected {
		return nil, ErrPointCheckoutLegalEvidenceRequired
	}
	snapshot, err := uc.loadPointCommercialRead(ctx, tx, sources, source.MerchantProfileID, source.AcceptancePointID, selections)
	if err != nil {
		return nil, err
	}

	sources.Policies = sources.Policies.ForPointRead(tx)
	readers := snapshot.readers()
	for i, selection := range selections {
		terms, err := uc.readPointCommercialInputs(ctx, tx, sources, source.MerchantProfileID, source.AcceptancePointID, selection, readers)
		var evidence PointCheckoutEvidence
		if err == nil {
			var offer model.PointCheckoutOfferFreeze
			offer, err = terms.annex.PreparePointCheckoutOffer(source, terms.check)
			if err == nil {
				var legal PointCheckoutLegalEvidence
				legal, err = uc.readPointLegalEvidence(ctx, source.MerchantProfileID, source.AcceptancePointID, offer.Master, offer.Annex, snapshot.readAgreement, snapshot.readConsent)
				if err == nil {
					evidence = PointCheckoutEvidence{Plan: terms.plan, Version: terms.check.Plan, Offer: offer, Legal: legal, FinancialPolicies: terms.policies}
				}
			}
		}

		if err != nil && !pointPublicationPlanRejected(err) {
			return nil, err
		}
		results[i] = PointCheckoutPlanEvidence{Evidence: evidence, Err: err}
	}
	return results, nil
}
