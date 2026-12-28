package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ResolvePublicIncludingPoint resolves either a legacy outlet or explicit
// Point publication using the same single client and token rate limit.
func (uc *UseCase) ResolvePublicIncludingPoint(
	ctx context.Context,
	input ResolvePublicInput,
	readPoint func(context.Context, repo.Conn, string, time.Time) (model.PublishedMerchantPointPaymentLink, error),
) (ResolvePublicOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.ResolvePublicIncludingPoint"

	if err := uc.enforceResolveClientRateLimit(ctx, input.TrustedClientKey); err != nil {
		return ResolvePublicOutput{}, err
	}

	link, err := uc.loadUsableLink(ctx, input.PublicToken, op)
	if err != nil {
		if readPoint == nil || !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return ResolvePublicOutput{}, err
		}

		point, err := uc.resolvePublishedPointAfterClientLimit(ctx, input.PublicToken, readPoint)
		if err != nil {
			return ResolvePublicOutput{}, err
		}

		return ResolvePublicOutput{
			ExternalMerchantID:  point.Publication.Scope.ExternalMerchantID,
			MerchantDisplayName: point.MerchantDisplayName,
			PurchaseChannel:     model.PaymentLinkPurchaseChannel,
			LinkStatus:          point.Publication.Link.Status,
			ValidUntil:          point.Publication.Link.ValidUntil,
		}, nil
	}

	if err := uc.enforceResolveTokenRateLimit(ctx, input.PublicToken); err != nil {
		return ResolvePublicOutput{}, err
	}

	var output ResolvePublicOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			merchantQ := uc.merchantProfile.Conn(conn)
			outletQ := uc.merchantOutlet.Conn(conn)

			merchant, err := merchantQ.GetByID(ctx, link.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			outlet, err := outletQ.GetByID(ctx, link.MerchantOutletID)
			if err != nil {
				return fmt.Errorf("%s: load source outlet: %w", op, err)
			}

			if link.ExternalMerchantID != merchant.ExternalMerchantID ||
				link.ExternalOutletID != outlet.ExternalOutletID ||
				!link.IsAcceptableAt(uc.clock.Now().UTC()) {
				return linkNotUsableError(fmt.Errorf("%s: public source attribution or lifecycle is invalid", op))
			}

			if err := merchantadmission.CheckPaymentLinkOutlet(merchant, outlet); err != nil {
				return linkNotUsableError(err)
			}

			linkQ := uc.paymentLink.Conn(conn)
			current, err := linkQ.OutletProjectionCurrent(ctx, merchant, outlet)
			if err != nil {
				return fmt.Errorf("%s: check merchant and outlet reference floors: %w", op, err)
			}

			if !current {
				return linkNotUsableError(repo.ErrStaleMerchantReference)
			}

			output = ResolvePublicOutput{
				ExternalMerchantID:  link.ExternalMerchantID,
				ExternalOutletID:    link.ExternalOutletID,
				MerchantDisplayName: merchant.DisplayName,
				OutletDisplayName:   outlet.DisplayName,
				PurchaseChannel:     link.PurchaseChannel,
				LinkStatus:          link.Status,
				ValidUntil:          link.ValidUntil,
			}

			return nil
		},
	)
	if err != nil {
		return ResolvePublicOutput{}, err
	}

	return output, nil
}
