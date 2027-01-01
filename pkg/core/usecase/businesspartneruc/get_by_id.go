package businesspartneruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetByID returns the business partner identified by its internal BNPL id.
// An unknown id is reported as resource-not-found.
func (uc *UseCase) GetByID(ctx context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	const op = "businesspartneruc.UseCase.GetByID"

	if id.IsZero() {
		return model.BusinessPartner{}, cerr.InvalidArgument(fmt.Errorf("%s: business partner id is required", op))
	}

	var partner model.BusinessPartner

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		partnerQ := uc.partners.Conn(conn)

		var err error

		partner, err = partnerQ.GetByID(ctx, id)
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
