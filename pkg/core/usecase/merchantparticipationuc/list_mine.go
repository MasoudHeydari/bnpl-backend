package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListMineInput lists the authenticated merchant's requests.
type ListMineInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// Page is the keyset pagination request.
	Page pagination.KeysetRequest
}

// ListMine lists the authenticated merchant's own participation requests. An
// empty result is a successful empty list.
func (uc *UseCase) ListMine(
	ctx context.Context,
	input ListMineInput,
) ([]model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationuc.UseCase.ListMine"

	merchantID, err := merchantFromAuth(ctx, op, input.Auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return nil, err
	}

	page := input.Page
	page.Normalize()

	err = page.Validate()
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	var requests []model.MerchantParticipationRequest

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		requestQ := uc.requests.Conn(conn)

		listed, err := requestQ.ListByExternalMerchantID(ctx, merchantID, page)
		if err != nil {
			return fmt.Errorf("%s: list requests: %w", op, err)
		}

		requests = listed

		return nil
	})
	if err != nil {
		return nil, err
	}

	if requests == nil {
		requests = []model.MerchantParticipationRequest{}
	}

	return requests, nil
}
