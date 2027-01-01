package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListChannelCatalog lists supported channels and, for merchant-wide readers,
// projects the existing profile and eligibility from a consistent snapshot.
// General discovery never creates a profile or asserts sales authorization.
func (uc *UseCase) ListChannelCatalog(ctx context.Context, input ListChannelsInput) ([]ChannelCatalogEntry, error) {
	const op = "merchanteligibilityuc.UseCase.ListChannelCatalog"

	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantPurchaseChannelEligibilitiesReadMerchant, false)
	if err != nil {
		return nil, err
	}

	entries := []ChannelCatalogEntry{
		{Channel: model.POSPurchaseChannel, SelectableForInitialParticipation: true},
		{Channel: model.OnlinePurchaseChannel, SelectableForInitialParticipation: true},
		{Channel: model.PaymentLinkPurchaseChannel, SelectableForInitialParticipation: true},
	}
	if !workspace.Scope.IsAllOutlets() {
		return entries, nil
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			profileQ := uc.merchantProfile.Tx(tx)
			profile, err := profileQ.GetByMerchantID(ctx, workspace.MerchantID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			eligibleQ := uc.channelEligible.Tx(tx)
			rows, err := eligibleQ.ListByMerchantProfileID(ctx, profile.ID, "")
			if err != nil {
				return fmt.Errorf("%s: list channel eligibilities: %w", op, err)
			}

			byChannel := make(map[model.PurchaseChannel]model.MerchantPurchaseChannelEligibility, len(rows))
			for _, row := range rows {
				byChannel[row.Channel] = row
			}

			for i := range entries {
				entry := &entries[i]
				entry.Requestable = !profile.Status.IsTerminal()

				if row, ok := byChannel[entry.Channel]; ok {
					entry.Eligibility = &row
					entry.Requestable = entry.Requestable && (row.Status == model.RejectedEligibilityStatus ||
						row.Status == model.RevokedEligibilityStatus)
				}
			}

			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return entries, nil
}
