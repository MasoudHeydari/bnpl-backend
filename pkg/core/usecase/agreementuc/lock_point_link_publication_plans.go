package agreementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointLinkPublicationPlanEvidence holds one exact plan's evidence or a
// plan-local business rejection. Storage failures abort the whole read.
type PointLinkPublicationPlanEvidence struct {
	Evidence PointLinkPublicationEvidence
	Err      error
}

// LockPointLinkPublicationPlans observes the same fenced Point and policy
// partitions for a Wizard read. Results preserve the input order, while locks
// are acquired in canonical plan order. No claim or publication is written.
func (uc *UseCase) LockPointLinkPublicationPlans(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	readActivation func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope) (model.PointActivationEvidence, error),
	selections []model.PointActivationPlanSelection,
) ([]PointLinkPublicationPlanEvidence, error) {
	const op = "agreementuc.UseCase.LockPointLinkPublicationPlans"
	results := make([]PointLinkPublicationPlanEvidence, len(selections))
	if len(selections) == 0 {
		return results, nil
	}
	if tx == nil || sources.Policies == nil || readActivation == nil {
		return nil, cerr.InternalError(fmt.Errorf("%s: transaction and evidence readers are required", op))
	}

	ordered, err := model.CanonicalPointActivationPlans(selections)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}
	index := make(map[model.PointActivationPlanSelection]int, len(selections))
	for i, selection := range selections {
		index[selection] = i
	}

	activation, err := readActivation(ctx, tx, scope)
	if err != nil {
		return nil, fmt.Errorf("%s: load active lifecycle: %w", op, err)
	}

	snapshot, err := uc.loadPointCommercialRead(ctx, tx, sources, scope.MerchantProfileID, scope.AcceptancePointID, ordered)
	if err != nil {
		return nil, err
	}
	if err := requirePointLocalProfile(snapshot.profile, scope); err != nil {
		return nil, err
	}

	sources.Policies = sources.Policies.ForPointRead(tx)
	readers := snapshot.readers()
	for _, selection := range ordered {
		terms, err := uc.readPointCommercialInputs(ctx, tx, sources, scope.MerchantProfileID, scope.AcceptancePointID, selection, readers)
		var evidence PointLinkPublicationEvidence
		if err == nil {
			var local PointActivationEvidence
			local, err = uc.pointLocalEvidenceFromTerms(ctx, scope, model.ActiveAcceptancePointStatus, terms, func(ctx context.Context, master, annex model.PointOfferAgreementFreeze) (PointCheckoutLegalEvidence, error) {
				return uc.readPointLegalEvidence(ctx, scope.MerchantProfileID, scope.AcceptancePointID, master, annex, snapshot.readAgreement, snapshot.readConsent)
			})
			if err == nil {
				evidence, err = pointLinkPublicationEvidence(local, activation)
			}
		}

		if err != nil && !pointPublicationPlanRejected(err) {
			return nil, err
		}

		results[index[selection]] = PointLinkPublicationPlanEvidence{Evidence: evidence, Err: err}
	}

	return results, nil
}

func pointPublicationPlanRejected(err error) bool {
	return errors.Is(err, model.ErrPointTermsNotCovered) ||
		errors.Is(err, ErrPointCheckoutLegalEvidenceRequired) ||
		errors.Is(err, dynamicpolicy.ErrNotConfigured) ||
		cerr.IsCode(err, cerr.CodeConflict) ||
		cerr.IsCode(err, cerr.CodeResourceNotFound) ||
		cerr.IsCode(err, cerr.CodeForbidden)
}
