package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GetPartnerAgreement reads one agreement in the authorized partner scope.
func (uc *UseCase) GetPartnerAgreement(ctx context.Context, id model.BusinessPartnerID, agreementID model.AgreementID) (Detail, error) {
	admin, err := uc.authorizePartnerRead(ctx, id)
	if err != nil {
		return Detail{}, err
	}

	detail, err := uc.GetAgreement(ctx, agreementID)
	if err != nil {
		return Detail{}, err
	}

	a := detail.Agreement
	if a.PartyType != model.BusinessPartnerAgreementPartyType || a.BusinessPartnerID == nil ||
		*a.BusinessPartnerID != id || (!admin && a.Status == model.DraftAgreementStatus) {
		return Detail{}, cerr.ResourceNotFound(fmt.Errorf("partner agreement not found"))
	}

	return detail, nil
}
