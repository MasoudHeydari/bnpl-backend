package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreatePartner creates a CheckoutSession for any merchant authenticated by
// terminal credentials, freezes purchase_channel and merchant_terminal_id from
// that terminal, resolves the merchant-asserted phone through CRS, and binds
// the BNPL customer when usable. It never creates a Decision/Offer or returns
// customer credit facts.
//
// Create never sends OTP, creates a Contract/PaymentAttempt, or calls Financial
// Core for money movement. The merchant may later PUT a PreferredCreditKind;
// the customer selects and prices a kind on the hosted surface.
//
// Phone financing rejections (CRS miss/suspend or missing BNPL profile)
// terminalize the session and return a public Forbidden error.
func (uc *UseCase) CreatePartner(
	ctx context.Context,
	input CreatePartnerInput,
) (CreatePartnerOutput, error) {
	if err := input.validate(); err != nil {
		uc.observer.SessionInputRejected(ctx, "invalid_input")
		return CreatePartnerOutput{}, err
	}

	// Partner Create must not accept a credit-kind selection. Preference is a
	// separate authenticated Partner command; customer selection is hosted.
	input.CreditKind = ""

	uc.observer.SessionCreateRequested(ctx, input.ExternalMerchantID)

	terminalID := input.MerchantTerminalID
	admitted, err := uc.admitPartnerCreateIfOrigination(
		ctx,
		input.CheckoutSessionRequest,
		input.PurchaseChannel,
	)
	if err != nil {
		return CreatePartnerOutput{}, err
	}

	session, result, err := uc.createOrReplaySession(
		ctx,
		input.CheckoutSessionRequest,
		nil,
		input.CustomerPhone,
		input.PurchaseChannel,
		&terminalID,
		admitted,
	)
	if errors.Is(err, errPartnerOriginationAdmissionRequired) {
		admitted, err = uc.admitPartnerNewCheckout(
			ctx,
			input.ExternalMerchantID,
			input.ExternalOutletID,
			input.PurchaseChannel,
		)
		if err != nil {
			return CreatePartnerOutput{}, err
		}

		session, result, err = uc.createOrReplaySession(
			ctx,
			input.CheckoutSessionRequest,
			nil,
			input.CustomerPhone,
			input.PurchaseChannel,
			&terminalID,
			admitted,
		)
	}
	if err != nil {
		return CreatePartnerOutput{}, err
	}

	switch result {
	case CreateResultAlreadyExists:
		uc.observer.SessionReplayed(ctx, session.ID)

	default:
		uc.observer.SessionCreated(ctx, session.ID)
	}

	uc.observer.HostedHandoffPrepared(ctx, session.ID)

	bound, bindErr := uc.ensureExternalCustomerBoundForPreview(ctx, session)
	if bindErr != nil {
		return CreatePartnerOutput{}, bindErr
	}

	return CreatePartnerOutput{
		Result:      result,
		Session:     bound,
		CheckoutURL: uc.hostedCheckoutURL(bound.PublicToken),
	}, nil
}

// ensureExternalCustomerBoundForPreview resolves CRS and binds the customer
// without creating a Decision. Used by Partner Create so later hosted selection
// and OTP already have a durable customer binding.
func (uc *UseCase) ensureExternalCustomerBoundForPreview(
	ctx context.Context,
	session model.CheckoutSession,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionuc.UseCase.ensureExternalCustomerBoundForPreview"

	if session.Origin != model.ExternalPartnerCheckoutSessionOrigin {
		return model.CheckoutSession{}, cerr.InternalError(
			fmt.Errorf("%s: expected external partner origin, got %q", op, session.Origin),
		)
	}

	if !session.Status.AllowsCustomerContinuation() {
		if session.Status == model.UnavailableCheckoutSessionStatus && session.CustomerID == nil {
			return session, checkoutCreditPurchaseUnavailableForPhoneError(
				fmt.Errorf("%s: replay of phone financing rejection", op),
			)
		}

		return session, nil
	}

	if session.CustomerID != nil && !session.CustomerID.IsZero() {
		// Partner Create can replay a bound Checkout after the merchant's
		// phone is reassigned. Do not keep a stale person binding.
		if err := uc.ensureBoundSessionMobileOwnership(ctx, session); err != nil {
			if terminateErr := uc.terminateReassignedCheckoutIfSafe(ctx, session, err); terminateErr != nil {
				return model.CheckoutSession{}, terminateErr
			}

			if isOpaqueMobileOwnershipFailure(err) {
				return model.CheckoutSession{}, checkoutCreditPurchaseUnavailableForPhoneError(err)
			}

			return model.CheckoutSession{}, err
		}

		return session, nil
	}

	now := uc.clock.Now().UTC()
	if session.IsExpiredAt(now) {
		expired, err := uc.persistExternalExpired(ctx, session.PublicToken)
		if err != nil {
			return model.CheckoutSession{}, err
		}

		return expired, checkoutSessionExpiredError()
	}

	phone, err := uc.decryptCustomerPhone(session)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	externalCustomerID, usable, err := uc.resolveExternalCustomerID(ctx, session, phone)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	if !usable {
		unavailable, unavailableErr := uc.persistExternalUnavailable(ctx, session.PublicToken)
		if unavailableErr != nil {
			return model.CheckoutSession{}, unavailableErr
		}

		return unavailable, checkoutCreditPurchaseUnavailableForPhoneError(
			fmt.Errorf("%s: customer reference did not yield a usable customer", op),
		)
	}

	bound, err := uc.bindExternalCustomer(ctx, session.PublicToken, externalCustomerID, phone)
	if err != nil {
		if isCreditPurchaseUnavailableForPhone(err) {
			unavailable, unavailableErr := uc.persistExternalUnavailable(ctx, session.PublicToken)
			if unavailableErr != nil {
				return model.CheckoutSession{}, unavailableErr
			}

			return unavailable, err
		}

		return model.CheckoutSession{}, err
	}

	return bound, nil
}

// CreatePartnerInput carries an external merchant hosted-handoff request.
//
// It deliberately has no customer field. An external merchant can never name a
// BNPL customer; Partner Create resolves the Merchant-asserted verified phone
// through Identity. Hosted OTP happens later and proves possession / authorizes
// the exact offer generation after customer selection.
type CreatePartnerInput struct {
	CheckoutSessionRequest

	// CustomerPhone is the raw merchant-asserted customer phone. Accepted format
	// is determined by MerchantProfile.Jurisdiction after the merchant profile
	// is loaded; this field is not yet canonical. It is canonicalized, then
	// encrypted at rest, and later proven by OTP on the hosted page.
	CustomerPhone string

	// PurchaseChannel is derived from the authenticated terminal (online|pos).
	// Never taken from the request body.
	PurchaseChannel model.PurchaseChannel

	// MerchantTerminalID is the authenticated partner terminal that creates the
	// session. Required for Partner Create; frozen onto the session.
	MerchantTerminalID model.MerchantTerminalID
}

// CreatePartnerOutput returns the merchant-safe hosted handoff.
//
// Partner Create never returns Offer economics or customer credit facts.
// Those belong to the hosted customer boundary after selection.
type CreatePartnerOutput struct {
	// Result reports whether the session was created or replayed.
	Result CreateResult

	// Session is the persisted checkout session.
	Session model.CheckoutSession

	// CheckoutURL is the hosted BNPL page the merchant redirects the browser to.
	CheckoutURL string
}
