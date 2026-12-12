package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
