package businesspartneruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetByExternalOrganizationID returns the business partner for an Identity
// organization. An unknown organization is reported as resource-not-found.
//
// It reads local BNPL state only and never calls the Identity Service.
func (uc *UseCase) GetByExternalOrganizationID(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	const op = "businesspartneruc.UseCase.GetByExternalOrganizationID"

	if externalOrganizationID.IsZero() {
		return model.BusinessPartner{}, cerr.InvalidArgument(fmt.Errorf("%s: external organization id is required", op))
	}

	var partner model.BusinessPartner

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		partnerQ := uc.partners.Conn(conn)

		var err error

		partner, err = partnerQ.GetByExternalOrganizationID(ctx, externalOrganizationID)
		if err != nil {
			return fmt.Errorf("%s: get business partner: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.BusinessPartner{}, err
	}

	return partner, nil
}
