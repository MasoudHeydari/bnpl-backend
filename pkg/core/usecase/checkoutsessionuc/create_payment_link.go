package checkoutsessionuc

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	paymentLinkReturnDestination = "payment-link"
	paymentLinkIdempotencyPrefix = "mpl:"
)

var paymentLinkCRSNationalCodePattern = regexp.MustCompile(`^[0-9]{10}$`)

// CreateFromPaymentLinkInput creates an internal checkout from a usable payment
// link for an authenticated BNPL customer (JWT subject + mobile).
type CreateFromPaymentLinkInput struct {
	// Link is the already-resolved usable payment-link version. PurchaseChannel
	// must be payment_link; the use case freezes it onto the session.
	Link model.MerchantPaymentLink

	// RequestedAmountMinor is the customer-entered checkout amount.
	RequestedAmountMinor uint64

	// Currency is the checkout currency.
	Currency model.Currency

	// IdempotencyKey scopes create/replay for this customer and link.
	IdempotencyKey string

	// ExternalSubjectID is the Identity subject from x-auth-subject-id.
	ExternalSubjectID model.ExternalSubjectID

	// MobileE164 is the gateway-injected auth mobile (x-auth-mobile-number).
	MobileE164 string
}

// CreateFromPaymentLinkOutput returns the bound internal checkout session.
type CreateFromPaymentLinkOutput struct {
	Session model.CheckoutSession
	Result  CreateResult
}

func (i CreateFromPaymentLinkInput) validate() error {
	if i.Link.ID.IsZero() {
		return validationError("REQUIRED", "payment_link_id", "error.payment_link_id_required")
	}

	if i.Link.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return validationError("INVALID", "purchase_channel", "error.purchase_channel_invalid")
	}

	if i.RequestedAmountMinor == 0 {
		return requestedAmountRequiredError()
	}

	if !i.Currency.IsValid() {
		return currencyInvalidError()
	}

	if strings.TrimSpace(i.IdempotencyKey) == "" {
		return validationError(
			"REQUIRED",
			"idempotency_key",
			"error.idempotency_key_required_supported_length",
		)
	}

	if i.ExternalSubjectID.IsZero() {
		return validationError("REQUIRED", "identity_subject_id", "error.identity_subject_id_required")
	}

	if strings.TrimSpace(i.MobileE164) == "" {
		return validationError("REQUIRED", "mobile", "error.auth_mobile_number_required")
	}

	return nil
}

// CreateFromPaymentLink creates or replays an internal checkout session for a
// payment-link purchase. The trusted purchase_channel is frozen as payment_link
// from the resolved link. No OTP, merchant phone, or terminal is involved.
func (uc *UseCase) CreateFromPaymentLink(
	ctx context.Context,
	input CreateFromPaymentLinkInput,
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.CreateFromPaymentLink"

	if err := input.validate(); err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	now := uc.clock.Now().UTC()
	if !input.Link.IsAcceptableAt(now) {
		return CreateFromPaymentLinkOutput{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: payment link is not usable", op),
		)
	}

	resolved, err := uc.resolvePaymentLinkCustomer(ctx, input.MobileE164)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	idempotencyKey := paymentLinkIdempotencyPrefix + input.IdempotencyKey
	merchantOrderID := paymentLinkMerchantOrderID(input.Link.RootLinkID, input.IdempotencyKey)

	var (
		session model.CheckoutSession
		result  CreateResult
	)

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					merchantProfileQ := uc.merchantProfile.Tx(tx)
					customerProfileQ := uc.customerProfile.Tx(tx)
					sessionQ := uc.checkoutSession.Tx(tx)

					profile, err := merchantProfileQ.GetByID(ctx, input.Link.MerchantProfileID)
					if err != nil {
						return fmt.Errorf("%s: load merchant profile: %w", op, err)
					}

					if !profile.Status.IsActive() {
						return merchantNotActiveError(
							fmt.Errorf("%s: merchant profile status is %q", op, profile.Status),
						)
					}

					if err := uc.requireOriginationEnabledJurisdiction(op, profile.Jurisdiction); err != nil {
						return err
					}

					customer, _, err := customerProfileQ.EnsureExists(
						ctx,
						input.ExternalSubjectID,
						resolved.ExternalCustomerID,
						profile.Jurisdiction,
						model.ActiveCustomerStatus,
						now,
						now,
						resolved.NationalCode,
					)
					if err != nil {
						return fmt.Errorf("%s: ensure customer profile: %w", op, err)
					}

					existing, err := sessionQ.LockByMerchantIdempotencyKey(
						ctx,
						profile.ID,
						idempotencyKey,
					)
					switch {
					case err == nil:
						if replayErr := assertPaymentLinkReplay(existing, input, customer.ID); replayErr != nil {
							return replayErr
						}

						session = existing
						result = CreateResultAlreadyExists

						return nil

					case !cerr.IsCode(err, cerr.CodeResourceNotFound):
						return fmt.Errorf("%s: lock by idempotency key: %w", op, err)
					}

					publicToken, err := model.GenerateCheckoutSessionToken(uc.random)
					if err != nil {
						return fmt.Errorf("%s: generate public token: %w", op, err)
					}

					returnURL := uc.checkoutURLs.Checkout(publicToken)
					if returnURL == "" {
						return cerr.InternalError(
							fmt.Errorf("%s: checkout public origin is not configured", op),
						)
					}

					created, err := sessionQ.CreateFromPaymentLink(
						ctx,
						profile.ID,
						input.Link.MerchantOutletID,
						input.Link.ID,
						merchantOrderID,
						idempotencyKey,
						publicToken,
						customer.ID,
						paymentLinkReturnDestination,
						returnURL,
						input.RequestedAmountMinor,
						input.Currency,
						now.Add(uc.ttl),
						now,
						now,
					)
					if err != nil {
						return err
					}

					if created.PurchaseChannel != model.PaymentLinkPurchaseChannel {
						return cerr.InternalError(fmt.Errorf(
							"%s: created session channel is %q",
							op,
							created.PurchaseChannel,
						))
					}

					session = created
					result = CreateResultCreated

					return nil
				},
			)
		},
	)
	if err != nil {
		if isPlausibleCreateConflict(err) {
			return uc.replayPaymentLinkAfterConflict(ctx, input, idempotencyKey, resolved.CustomerID)
		}

		return CreateFromPaymentLinkOutput{}, err
	}

	return CreateFromPaymentLinkOutput{Session: session, Result: result}, nil
}

type paymentLinkResolvedCustomer struct {
	ExternalCustomerID model.ExternalCustomerID
	CustomerID         model.CustomerID
	NationalCode       string
}

func (uc *UseCase) resolvePaymentLinkCustomer(
	ctx context.Context,
	mobileE164 string,
) (paymentLinkResolvedCustomer, error) {
	const op = "checkoutsessionuc.UseCase.resolvePaymentLinkCustomer"

	mobile := strings.TrimSpace(mobileE164)
	if mobile == "" || !strings.HasPrefix(mobile, "+") {
		return paymentLinkResolvedCustomer{}, validationError(
			"INVALID",
			"mobile",
			"error.auth_mobile_number_invalid",
		)
	}

	resolved, err := uc.customerResolver.ResolveByMobile(
		ctx,
		extcustomer.ResolveByMobileInput{MobileE164: mobile},
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return paymentLinkResolvedCustomer{}, checkoutCreditPurchaseUnavailableForPhoneError(err)
		}

		return paymentLinkResolvedCustomer{}, fmt.Errorf("%s: resolve customer by mobile: %w", op, err)
	}

	if resolved.ExternalCustomerID.IsZero() {
		return paymentLinkResolvedCustomer{}, cerr.InternalError(
			fmt.Errorf("%s: customer reference returned empty customer id", op),
		)
	}

	if resolved.Status != extcustomer.ActiveStatus {
		return paymentLinkResolvedCustomer{}, checkoutCreditPurchaseUnavailableForPhoneError(
			fmt.Errorf("%s: customer reference status is %q", op, resolved.Status),
		)
	}

	if !paymentLinkCRSNationalCodePattern.MatchString(resolved.NationalCode) {
		return paymentLinkResolvedCustomer{}, cerr.InternalError(
			fmt.Errorf("%s: customer reference returned invalid national code", op),
		)
	}

	return paymentLinkResolvedCustomer{
		ExternalCustomerID: resolved.ExternalCustomerID,
		NationalCode:       resolved.NationalCode,
	}, nil
}

func assertPaymentLinkReplay(
	existing model.CheckoutSession,
	input CreateFromPaymentLinkInput,
	customerID model.CustomerID,
) error {
	const op = "checkoutsessionuc.assertPaymentLinkReplay"

	if existing.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return merchantOrderConflictError(fmt.Errorf("%s: purchase channel changed on replay", op))
	}

	if existing.Origin != model.InternalCheckoutSessionOrigin {
		return merchantOrderConflictError(fmt.Errorf("%s: origin changed on replay", op))
	}

	if existing.MerchantPaymentLinkID == nil || *existing.MerchantPaymentLinkID != input.Link.ID {
		return merchantOrderConflictError(fmt.Errorf("%s: payment link changed on replay", op))
	}

	if existing.RequestedAmountMinor != input.RequestedAmountMinor || existing.Currency != input.Currency {
		return merchantOrderConflictError(fmt.Errorf("%s: amount changed on replay", op))
	}

	if existing.CustomerID == nil || *existing.CustomerID != customerID {
		return checkoutCustomerIdentityConflictError(fmt.Errorf(
			"%s: session belongs to another customer",
			op,
		))
	}

	return nil
}

func (uc *UseCase) replayPaymentLinkAfterConflict(
	ctx context.Context,
	input CreateFromPaymentLinkInput,
	idempotencyKey string,
	_ model.CustomerID,
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.replayPaymentLinkAfterConflict"

	var session model.CheckoutSession

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			sessionQ := uc.checkoutSession.Conn(conn)
			merchantQ := uc.merchantProfile.Conn(conn)

			profile, err := merchantQ.GetByID(ctx, input.Link.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			existing, err := sessionQ.GetByMerchantIdempotencyKey(ctx, profile.ID, idempotencyKey)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return checkoutSessionCreateUnresolvedConflictError()
				}

				return err
			}

			if replayErr := assertPaymentLinkReplay(existing, input, model.CustomerID{}); replayErr != nil {
				return replayErr
			}

			session = existing

			return nil
		},
	)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	return CreateFromPaymentLinkOutput{
		Session: session,
		Result:  CreateResultAlreadyExists,
	}, nil
}

func paymentLinkMerchantOrderID(
	rootID model.MerchantPaymentLinkID,
	idempotencyKey string,
) string {
	orderID := "mpl:" + rootID.String() + ":" + strings.TrimSpace(idempotencyKey)
	if len(orderID) <= model.MaxCheckoutSessionMerchantOrderIDLength {
		return orderID
	}

	return orderID[:model.MaxCheckoutSessionMerchantOrderIDLength]
}
