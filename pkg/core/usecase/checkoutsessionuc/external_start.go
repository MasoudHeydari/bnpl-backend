package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// bindExternalCustomer attaches an already-registered BNPL customer (resolved
// via CRS phone → external_customer_id) to the session.
//
// This runs during Partner Create / customer selection offer preparation.
// Binding records Customer Reference resolution, not OTP possession proof or
// purchase authorization. Profiles are never created here: a CRS customer
// without a BNPL profile is a deterministic financing rejection. A session
// already bound to a different customer fails closed.
func (uc *UseCase) bindExternalCustomer(
	ctx context.Context,
	token model.CheckoutSessionToken,
	externalCustomerID model.ExternalCustomerID,
	expectedPhone string,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionuc.UseCase.bindExternalCustomer"

	var (
		session model.CheckoutSession
		expired bool
	)

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					sessionQ := uc.checkoutSession.Tx(tx)
					customerProfileQ := uc.customerProfile.Tx(tx)

					locked, lockedExpired, err := uc.lockExternalContinuable(ctx, tx, token)
					if err != nil {
						return err
					}

					if lockedExpired {
						expired = true

						return nil
					}

					// The phone resolved by CRS must still be the one persisted in
					// the locked session before BindCustomer can acquire a claim.
					phone, err := uc.decryptCustomerPhone(locked)
					if err != nil {
						return err
					}
					if phone != expectedPhone || expectedPhone == "" {
						return checkoutCustomerIdentityConflictError(fmt.Errorf("%s: phone binding changed during CRS resolution", op))
					}

					profile, err := customerProfileQ.GetByExternalCustomerID(ctx, externalCustomerID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return checkoutCreditPurchaseUnavailableForPhoneError(
								fmt.Errorf("%s: bnpl customer profile not found", op),
							)
						}

						return err
					}

					if locked.CustomerID != nil && *locked.CustomerID != profile.ID {
						return checkoutCustomerIdentityConflictError(
							fmt.Errorf("%s: session belongs to another customer", op),
						)
					}

					now := uc.clock.Now().UTC()

					bound, err := sessionQ.BindCustomer(ctx, locked.ID, profile.ID, now)
					if err != nil {
						return err
					}

					session = bound

					return nil
				},
			)
		},
	)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	if expired {
		return model.CheckoutSession{}, checkoutSessionExpiredError()
	}

	return session, nil
}

// merchantDisplayName loads the trusted BNPL merchant display name for OTP
// notification templating. Partner request labels are never used.
func (uc *UseCase) merchantDisplayName(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
) (string, error) {
	const op = "checkoutsessionuc.UseCase.merchantDisplayName"

	var name string

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantQ := uc.merchantProfile.Conn(conn)
		merchant, getErr := merchantQ.GetByID(ctx, merchantProfileID)
		if getErr != nil {
			return getErr
		}

		name = merchant.DisplayName

		return nil
	})
	if err != nil {
		return "", fmt.Errorf("%s: load merchant profile: %w", op, err)
	}

	if name == "" {
		return "", cerr.InternalError(fmt.Errorf("%s: merchant display name is empty", op))
	}

	return name, nil
}
