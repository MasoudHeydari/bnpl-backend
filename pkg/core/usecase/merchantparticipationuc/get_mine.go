package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetInput identifies one request visible to the authenticated merchant.
type GetInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// RequestID identifies the request.
	RequestID model.MerchantParticipationRequestID
}

// GetMine returns one participation request of the authenticated merchant.
//
// A request that belongs to another merchant is reported as not found, so
// merchants can never probe each other's requests.
func (uc *UseCase) GetMine(ctx context.Context, input GetInput) (model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationuc.UseCase.GetMine"

	merchantID, err := merchantFromAuth(ctx, op, input.Auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	if input.RequestID.IsZero() {
		return model.MerchantParticipationRequest{}, cerr.InvalidArgument(
			fmt.Errorf("%s: request id is required", op),
		)
	}

	var request model.MerchantParticipationRequest

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		requestQ := uc.requests.Conn(conn)

		loaded, err := requestQ.GetByID(ctx, input.RequestID)
		if err != nil {
			return fmt.Errorf("%s: load request: %w", op, err)
		}

		if loaded.ExternalMerchantID != merchantID {
			return requestNotFound(fmt.Errorf("%s: request does not belong to merchant", op))
		}

		request = loaded

		return nil
	})
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	return request, nil
}
