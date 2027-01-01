package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// ListOnboardingSalesChannelsInput carries only pagination and authenticated identity.
type ListOnboardingSalesChannelsInput struct {
	Auth      permission.AuthContext
	PageSize  uint32
	PageToken string
}

// ListSalesChannels returns the authoritative Merchant-owned channel page;
// listing does not attest eligibility or create a draft or Acceptance Point.
func (u *OnboardingDrafts) ListSalesChannels(ctx context.Context, in ListOnboardingSalesChannelsInput) (merchant.ListSalesChannelsResult, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.ListSalesChannels"

	owner, err := wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return merchant.ListSalesChannelsResult{}, err
	}

	if in.PageSize > 100 {
		return merchant.ListSalesChannelsResult{}, cerr.InvalidArgument(merchant.ErrInvalidRequest)
	}

	if in.PageSize == 0 {
		in.PageSize = 50
	}

	page, err := u.reference.ListSalesChannels(ctx, owner, in.PageSize, in.PageToken)
	if err != nil {
		if errors.Is(err, merchant.ErrInvalidRequest) || errors.Is(err, merchant.ErrInvalidPageToken) {
			return merchant.ListSalesChannelsResult{}, cerr.InvalidArgument(err)
		}

		if errors.Is(err, merchant.ErrReferenceNotFound) {
			return merchant.ListSalesChannelsResult{}, cerr.ResourceNotFound(err)
		}

		return merchant.ListSalesChannelsResult{}, cerr.ServiceUnavailable(fmt.Errorf("%s: Merchant reference unavailable: %w", op, err))
	}

	if page.ObservedAt.IsZero() || page.ObservedAt.After(u.clock.Now()) {
		return merchant.ListSalesChannelsResult{}, cerr.ServiceUnavailable(fmt.Errorf("%s: invalid observation: %w", op, merchant.ErrProtocolFailure))
	}

	for _, channel := range page.Channels {
		if channel.MerchantID != owner {
			return merchant.ListSalesChannelsResult{}, cerr.ServiceUnavailable(fmt.Errorf("%s: mismatched channel owner: %w", op, merchant.ErrProtocolFailure))
		}
	}

	return page, nil
}
