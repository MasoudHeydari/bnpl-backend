package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListPartnerAgreements returns partner-owned agreements after scoped authorization.
func (uc *UseCase) ListPartnerAgreements(ctx context.Context, id model.BusinessPartnerID, status model.AgreementStatus) ([]model.Agreement, error) {
	admin, err := uc.authorizePartnerRead(ctx, id)
	if err != nil {
		return nil, err
	}

	items, err := uc.ListAgreements(ctx, repo.AgreementListFilter{
		AgreementType:     model.OrganizationalCreditGuaranteeAgreementType,
		Status:            status,
		BusinessPartnerID: &id,
	})
	if err != nil {
		return nil, err
	}

	if admin {
		return items, nil
	}

	scoped := make([]model.Agreement, 0, len(items))
	for _, a := range items {
		if a.BusinessPartnerID != nil && *a.BusinessPartnerID == id && a.Status != model.DraftAgreementStatus {
			scoped = append(scoped, a)
		}
	}

	return scoped, nil
}
