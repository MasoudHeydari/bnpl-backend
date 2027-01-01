package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RefreshActivePointLegal revalidates the frozen contracting party for a
// live publication or first financial confirmation, never an activation request.
func (uc *UseCase) RefreshActivePointLegal(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointLinkPublicationEvidence,
) (PointActivationLegalObservation, error) {
	proof, err := uc.refreshPointLegal(ctx, scope, evidence.Local, model.ActiveAcceptancePointStatus)
	if err != nil {
		return PointActivationLegalObservation{}, err
	}

	if evidence.Activation.MerchantReferenceVersion <= 0 ||
		proof.MerchantVersion() < evidence.Activation.MerchantReferenceVersion {
		return PointActivationLegalObservation{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return proof, nil
}
