package merchantpaymentlinkuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// LoadUsableByPublicToken returns the payment-link version addressed by token
// when it is active or still within a retiring grace window.
func (uc *UseCase) LoadUsableByPublicToken(
	ctx context.Context,
	publicToken string,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.LoadUsableByPublicToken"

	return uc.loadUsableLink(ctx, publicToken, op)
}
