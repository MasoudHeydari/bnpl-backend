package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdminGet returns any participation request for the admin review queue.
func (uc *UseCase) AdminGet(
	ctx context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationuc.UseCase.AdminGet"

	if id.IsZero() {
		return model.MerchantParticipationRequest{}, cerr.InvalidArgument(
			fmt.Errorf("%s: request id is required", op),
		)
	}

	var request model.MerchantParticipationRequest

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		requestQ := uc.requests.Conn(conn)

		loaded, err := requestQ.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: load request: %w", op, err)
		}

		request = loaded

		return nil
	})
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	return request, nil
}
