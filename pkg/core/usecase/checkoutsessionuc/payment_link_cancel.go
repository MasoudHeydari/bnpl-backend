package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CancelPaymentLinkSession cancels only the authenticated customer's exact
// Outlet checkout. Historical source identity is sufficient: cancelling a
// prior commitment must not depend on the source still being available.
func (uc *UseCase) CancelPaymentLinkSession(ctx context.Context, in GetPaymentLinkSessionInput) (CancelOutput, error) {
	const op = "checkoutsessionuc.UseCase.CancelPaymentLinkSession"
	if err := validateCheckoutSessionToken(in.Token); err != nil {
		return CancelOutput{}, err
	}
	if in.ExternalCustomerID.IsZero() {
		return CancelOutput{}, externalCustomerIDRequiredError()
	}

	return uc.cancelByPublicToken(ctx, in.Token, model.CustomerCanceledCheckoutReason,
		func(ctx context.Context, tx repo.Tx, session model.CheckoutSession) error {
			// A published Point session must never fall back to Outlet handling.
			if session.MerchantOutletID.IsZero() {
				return checkoutSessionNotFoundError(fmt.Errorf("%s: checkout has no outlet", op))
			}
			if err := assertPaymentLinkSession(session, in.PaymentLinkID, op); err != nil {
				return err
			}
			return uc.customerAuthorizer(in.ExternalCustomerID)(ctx, tx, session)
		})
}
