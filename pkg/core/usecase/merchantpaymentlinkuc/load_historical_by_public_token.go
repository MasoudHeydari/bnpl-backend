package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// LoadHistoricalByPublicToken resolves exact source attribution for an
// authenticated checkout continuation. It does not authorize any purchase.
func (uc *UseCase) LoadHistoricalByPublicToken(
	ctx context.Context,
	publicToken string,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.LoadHistoricalByPublicToken"

	if err := merchantpaymentlink.ValidatePublicTokenFormat(publicToken); err != nil {
		return model.MerchantPaymentLink{}, linkNotFoundError(err)
	}

	var link model.MerchantPaymentLink

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			found, err := linkQ.GetByPublicToken(ctx, publicToken)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return linkNotFoundError(err)
				}

				return fmt.Errorf("%s: load payment link: %w", op, err)
			}

			if found.PurchaseChannel != model.PaymentLinkPurchaseChannel {
				return linkNotUsableError(fmt.Errorf(
					"%s: unexpected purchase channel %q",
					op,
					found.PurchaseChannel,
				))
			}

			link = found

			return nil
		},
	)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	return link, nil
}
