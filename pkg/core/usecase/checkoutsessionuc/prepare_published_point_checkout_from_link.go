package checkoutsessionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PreparePublishedPointCheckoutFromLink verifies a public Point token and
// buyer, then rechecks the exact published activation under the local write
// fence. This prepares internal evidence only; it returns no checkout token
// and never creates a financial obligation or starts a payment.
func (uc *UseCase) PreparePublishedPointCheckoutFromLink(
	ctx context.Context,
	input PointCheckoutFromLinkInput,
	readPublication func(context.Context, string) (model.PublishedMerchantPointPaymentLink, error),
) (model.PointCheckoutSource, error) {
	result, _, err := uc.preparePublishedPointCheckoutFromLink(ctx, input, readPublication)

	return result, err
}
