package agreementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// LockSharedPointPublicationEvidence requires at least one currently offered
// plan as a local witness of readiness. The witness is not a plan selection
// for the link or its buyers and must never be persisted onto the link.
func (uc *UseCase) LockSharedPointPublicationEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	readActivation func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope) (model.PointActivationEvidence, error),
	readSelections func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, time.Time) ([]model.PointActivationPlanSelection, error),
) (PointLinkPublicationEvidence, error) {
	const op = "agreementuc.UseCase.LockSharedPointPublicationEvidence"
	if readActivation == nil || readSelections == nil {
		return PointLinkPublicationEvidence{}, cerr.InternalError(fmt.Errorf("%s: current point evidence readers required", op))
	}
	candidates, err := readSelections(ctx, tx, scope, uc.clock.Now().UTC())
	if err != nil {
		return PointLinkPublicationEvidence{}, err
	}
	if len(candidates) == 0 {
		return PointLinkPublicationEvidence{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}
	ordered, err := model.CanonicalPointActivationPlans(candidates)
	if err != nil {
		return PointLinkPublicationEvidence{}, err
	}
	for _, selection := range ordered {
		evidence, err := uc.LockPointLinkPublicationEvidence(ctx, tx, sources, scope, readActivation, selection)
		if err == nil {
			return evidence, nil
		}
		if errors.Is(err, model.ErrPointTermsNotCovered) || errors.Is(err, ErrPointCheckoutLegalEvidenceRequired) || errors.Is(err, dynamicpolicy.ErrNotConfigured) {
			continue
		}
		return PointLinkPublicationEvidence{}, err
	}
	return PointLinkPublicationEvidence{}, cerr.Conflict(model.ErrPointTermsNotCovered)
}
