package checkoutsessionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CancelByTokenInput carries a browser cancellation using the public token.
type CancelByTokenInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
}

// CancelByToken cancels a checkout abandoned from the hosted page.
//
// FIXME(checkout-cancel-attribution): Possession of the public checkout
// token does not prove the caller is the customer; the merchant also
// receives this token at Create. Therefore customer_canceled is currently
// an inferred channel reason, not authenticated actor attribution.
// Revisit cancellation authorization and audit semantics separately.
func (uc *UseCase) CancelByToken(
	ctx context.Context,
	input CancelByTokenInput,
) (CancelOutput, error) {
	if err := input.Token.Validate(); err != nil {
		return CancelOutput{}, checkoutSessionTokenInvalidError(err)
	}

	return uc.cancelByPublicToken(
		ctx,
		input.Token,
		model.CustomerCanceledCheckoutReason,
		uc.publicTokenAuthorizer(),
	)
}
