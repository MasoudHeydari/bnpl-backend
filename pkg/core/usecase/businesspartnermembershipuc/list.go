package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListInput selects the memberships of one business partner.
type ListInput struct {
	// BusinessPartnerID is the partner whose memberships are listed.
	BusinessPartnerID model.BusinessPartnerID

	// Limit bounds the page; zero selects DefaultListLimit.
	Limit uint
}

// List returns the memberships of a business partner. An empty result is a
// successful empty state.
func (uc *UseCase) List(ctx context.Context, input ListInput) ([]model.BusinessPartnerMembership, error) {
	const op = "businesspartnermembershipuc.UseCase.List"

	if input.BusinessPartnerID.IsZero() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: business partner id is required", op))
	}

	limit := input.Limit
	if limit == 0 {
		limit = DefaultListLimit
	}

	var memberships []model.BusinessPartnerMembership

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		partnerQ := uc.partners.Conn(conn)
		membershipQ := uc.memberships.Conn(conn)

		_, err := partnerQ.GetByID(ctx, input.BusinessPartnerID)
		if err != nil {
			return fmt.Errorf("%s: load business partner: %w", op, err)
		}

		memberships, err = membershipQ.ListByPartner(ctx, input.BusinessPartnerID, limit)
		if err != nil {
			return fmt.Errorf("%s: list memberships: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return memberships, nil
}
