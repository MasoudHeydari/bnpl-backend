package checkoutsessionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CancelByMerchantInput carries a merchant cancellation.
type CancelByMerchantInput struct {
	// CheckoutSessionToken is the public token of the checkout being canceled.
	CheckoutSessionToken model.CheckoutSessionToken

	// ExternalMerchantID is the authenticated merchant identity.
	ExternalMerchantID model.ExternalMerchantID

	// MerchantOutletID is the authenticated terminal's outlet. Required: a
	// credential for Outlet A must not cancel Outlet B checkouts.
	MerchantOutletID model.MerchantOutletID
}

// CancelByMerchant cancels a checkout the merchant owns.
//
// Cancellation is idempotent: an already-canceled checkout succeeds and returns
// the same return URL. The cancellation reason is merchant_canceled for
// integration events; merchant-facing status stays canceled.
func (uc *UseCase) CancelByMerchant(
	ctx context.Context,
	input CancelByMerchantInput,
) (CancelOutput, error) {
	if err := input.CheckoutSessionToken.Validate(); err != nil {
		return CancelOutput{}, checkoutSessionTokenInvalidError(err)
	}

	if input.ExternalMerchantID.IsZero() {
		return CancelOutput{}, merchantIDRequiredError()
	}

	if input.MerchantOutletID.IsZero() {
		return CancelOutput{}, outletIDRequiredError()
	}

	return uc.cancelByPublicToken(
		ctx,
		input.CheckoutSessionToken,
		model.MerchantCanceledCheckoutReason,
		uc.merchantOutletAuthorizer(input.ExternalMerchantID, input.MerchantOutletID),
	)
}
