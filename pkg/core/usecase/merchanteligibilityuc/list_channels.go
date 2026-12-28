package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListChannels lists the authenticated merchant's channel eligibilities. A
// merchant without a profile or eligibilities gets an empty list.
func (uc *UseCase) ListChannels(
	ctx context.Context,
	input ListChannelsInput,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	const op = "merchanteligibilityuc.UseCase.ListChannels"

	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantPurchaseChannelEligibilitiesReadMerchant, true)
	if err != nil {
		return nil, err
	}

	eligibilities := []model.MerchantPurchaseChannelEligibility{}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := uc.merchantProfile.Conn(conn)
		eligibilityQ := uc.channelEligible.Conn(conn)

		profile, err := profileQ.GetByMerchantID(ctx, workspace.MerchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			return fmt.Errorf("%s: load merchant profile: %w", op, err)
		}

		listed, err := eligibilityQ.ListByMerchantProfileID(ctx, profile.ID, "")
		if err != nil {
			return fmt.Errorf("%s: list eligibilities: %w", op, err)
		}

		if listed != nil {
			eligibilities = listed
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return eligibilities, nil
}
