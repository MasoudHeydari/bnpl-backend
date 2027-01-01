package checkoutsessionuc

import "context"

// RequireLogicalPaymentConfirmation recognizes an authenticated Checkout
// payment, but declines to use an unscoped generic retry for a new buyer
// action. Only the original checkout's confirmation path can validate token,
// OTP (where required), current generation, source and SEP consent.
func (uc *UseCase) RequireLogicalPaymentConfirmation(ctx context.Context, in GetLogicalPaymentInput) error {
	if _, err := uc.GetLogicalPaymentForCustomer(ctx, in); err != nil {
		return err
	}
	return checkoutPaymentConfirmationRequiredError()
}
