package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdminListInput lists requests for the admin review queue.
type AdminListInput struct {
	// Filter narrows the listing.
	Filter repo.MerchantParticipationRequestListFilter

	// Page is the keyset pagination request.
	Page pagination.KeysetRequest
}

// AdminList lists participation requests for the admin review queue. An empty
// result is a successful empty list.
func (uc *UseCase) AdminList(
	ctx context.Context,
	input AdminListInput,
) ([]model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationuc.UseCase.AdminList"

	if input.Filter.Status != "" && !input.Filter.Status.IsValid() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: unknown status %q", op, input.Filter.Status))
	}

	page := input.Page
	page.Normalize()

	err := page.Validate()
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	var requests []model.MerchantParticipationRequest

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		requestQ := uc.requests.Conn(conn)

		listed, err := requestQ.List(ctx, input.Filter, page)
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
