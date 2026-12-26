package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SelectCreditKindInput is the Partner continuation that records an advisory
// PreferredCreditKind after the merchant-site selection UI. It never selects,
// evaluates, or prices a credit kind for the customer.
type SelectCreditKindInput struct {
	// Token is the public checkout session token returned by CreatePartner.
	Token model.CheckoutSessionToken
	// ExternalMerchantID must match the terminal-authenticated merchant.
	ExternalMerchantID model.ExternalMerchantID
	// MerchantOutletID is the authenticated terminal's outlet. Required so a
	// credential for Outlet A cannot set preference for Outlet B checkouts.
	MerchantOutletID model.MerchantOutletID
	// CreditKind is the merchant-communicated preference
	// (pay_in_installments or pay_next_month).
	CreditKind model.CreditKind
}

// SelectCreditKindOutput returns the session after the preference was stored.
// Preferrence never creates a Decision or Offer.
type SelectCreditKindOutput struct {
	Session model.CheckoutSession
}

func (i SelectCreditKindInput) validate() error {
	if err := validateCheckoutSessionToken(i.Token); err != nil {
		return err
	}

	if i.ExternalMerchantID.IsZero() {
		return validationError("REQUIRED", "external_merchant_id", "error.merchant_id_required")
	}

	if i.MerchantOutletID.IsZero() {
		return validationError("REQUIRED", "outlet_id", "error.outlet_id_required")
	}

	if !i.CreditKind.IsValid() {
		return validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	return nil
}

// SelectCreditKind stores PreferredCreditKind via SetPreferredCreditKind.
//
// The API path remains PUT .../credit-kind for Partner stability. It never
// bumps evaluation_generation, clears a Decision, or prepares an Offer.
// After the customer has selected a kind, a later preference PUT is still
// stored but has no effect on evaluation.
func (uc *UseCase) SelectCreditKind(
	ctx context.Context,
	input SelectCreditKindInput,
) (SelectCreditKindOutput, error) {
	if err := input.validate(); err != nil {
		return SelectCreditKindOutput{}, err
	}

	if err := uc.assertPartnerOwnsOpenSession(
		ctx,
		input.Token,
		input.ExternalMerchantID,
		input.MerchantOutletID,
	); err != nil {
		return SelectCreditKindOutput{}, err
	}

	session, err := uc.setPartnerPreferredCreditKind(
		ctx,
		input.Token,
		input.ExternalMerchantID,
		input.MerchantOutletID,
		input.CreditKind,
	)
	if err != nil {
		return SelectCreditKindOutput{}, err
	}

	return SelectCreditKindOutput{Session: session}, nil
}

func (uc *UseCase) setPartnerPreferredCreditKind(
	ctx context.Context,
	token model.CheckoutSessionToken,
	externalMerchantID model.ExternalMerchantID,
	merchantOutletID model.MerchantOutletID,
	kind model.CreditKind,
) (session model.CheckoutSession, err error) {
	const op = "checkoutsessionuc.UseCase.setPartnerPreferredCreditKind"

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			checkoutSessionQ := uc.checkoutSession.Tx(tx)
			locked, lockErr := uc.lockExternalSession(ctx, tx, token)
			if lockErr != nil {
				return lockErr
			}

			merchantQ := uc.merchantProfile.Tx(tx)
			merchant, merchantErr := merchantQ.GetByID(ctx, locked.MerchantProfileID)
			if merchantErr != nil {
				return merchantErr
			}

			if merchant.ExternalMerchantID != externalMerchantID ||
				!locked.OwnedByOutlet(merchantOutletID) {
				return checkoutSessionNotFoundError(fmt.Errorf(
					"%s: checkout does not belong to merchant or outlet", op,
				))
			}

			if locked.Status != model.OpenCheckoutSessionStatus {
				return checkoutSessionNotContinuableError(fmt.Errorf(
					"%s: checkout status %q", op, locked.Status,
				))
			}

			now := uc.clock.Now().UTC()
			if locked.IsExpiredAt(now) {
				return checkoutSessionExpiredError()
			}

			if locked.PreferredCreditKind == kind {
				session = locked
				return nil
			}

			updated, setErr := checkoutSessionQ.SetPreferredCreditKind(
				ctx,
				locked.ID,
				kind,
				now,
			)
			if setErr != nil {
				return setErr
			}

			session = updated
			return nil
		})
	})

	return session, err
}

// assertPartnerOwnsOpenSession checks merchant/outlet ownership with a
// read-only load before preference mutation. Preference never touches customer
// credit, so CRS revalidation is not required.
func (uc *UseCase) assertPartnerOwnsOpenSession(
	ctx context.Context,
	token model.CheckoutSessionToken,
	merchantID model.ExternalMerchantID,
	outletID model.MerchantOutletID,
) error {
	const op = "checkoutsessionuc.UseCase.assertPartnerOwnsOpenSession"

	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		sessionQ := uc.checkoutSession.Conn(conn)
		found, err := sessionQ.GetByPublicToken(ctx, token)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return checkoutSessionNotFoundError(err)
			}

			return fmt.Errorf("%s: load checkout: %w", op, err)
		}

		if found.Origin != model.ExternalPartnerCheckoutSessionOrigin {
			return checkoutSessionNotFoundError(fmt.Errorf("%s: checkout origin is not external", op))
		}

		merchantQ := uc.merchantProfile.Conn(conn)
		merchant, err := merchantQ.GetByID(ctx, found.MerchantProfileID)
		if err != nil {
			return fmt.Errorf("%s: load merchant: %w", op, err)
		}

		if merchant.ExternalMerchantID != merchantID || !found.OwnedByOutlet(outletID) {
			return checkoutSessionNotFoundError(
				fmt.Errorf("%s: checkout belongs to a different merchant or outlet", op),
			)
		}

		return nil
	})
}
