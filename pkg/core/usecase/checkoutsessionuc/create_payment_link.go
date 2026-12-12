package checkoutsessionuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	paymentLinkReturnDestination       = "payment-link"
	paymentLinkIdempotencyPrefix       = "mpl:v1:"
	maxPaymentLinkIdempotencyKeyLength = 256
)

var errPaymentLinkCreateAdmissionRequired = errors.New("new payment link checkout requires current presence admission")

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

	// IdempotencyKey scopes create/replay to this customer and logical link root.
	// Retrying through a different source version conflicts; it never rebinds.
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
	if i.Link.ID.IsZero() || i.Link.RootLinkID.IsZero() {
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

	key := strings.TrimSpace(i.IdempotencyKey)
	switch {
	case key == "":
		return validationError("REQUIRED", "idempotency_key", "error.idempotency_key_required_supported_length")

	case len(key) > maxPaymentLinkIdempotencyKeyLength:
		return validationError("MAX_LENGTH", "idempotency_key", "error.idempotency_key_required_supported_length")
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

	input.IdempotencyKey = strings.TrimSpace(input.IdempotencyKey)
	err := input.validate()
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	if !input.Link.IsAcceptableAt(uc.clock.Now().UTC()) {
		return CreateFromPaymentLinkOutput{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: payment link is not usable", op),
		)
	}

	resolved, err := uc.resolvePaymentLinkCustomer(ctx, input.MobileE164)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	// First check for an exact replay without calling Merchant Reference.
	// A new checkout needs evidence from outside the write transaction.
	output, err := uc.createOrReplayPaymentLink(ctx, input, resolved, nil)
	if !errors.Is(err, errPaymentLinkCreateAdmissionRequired) {
		return output, err
	}

	evidence, admissionErr := uc.paymentLinkAdmission.Preflight(ctx, input.Link)
	if admissionErr != nil {
		// A concurrent admitted caller may have committed during preflight.
		// Recheck only for a winner; this path still cannot originate.
		output, err = uc.createOrReplayPaymentLink(ctx, input, resolved, nil)
		if errors.Is(err, errPaymentLinkCreateAdmissionRequired) {
			return CreateFromPaymentLinkOutput{}, admissionErr
		}

		return output, err
	}

	return uc.createOrReplayPaymentLink(ctx, input, resolved, &evidence)
}

func (uc *UseCase) createOrReplayPaymentLink(
	ctx context.Context,
	input CreateFromPaymentLinkInput,
	resolved paymentLinkResolvedCustomer,
	evidence *extmerchant.AdmissionEvidence,
) (CreateFromPaymentLinkOutput, error) {
	var (
		output    CreateFromPaymentLinkOutput
		attempted model.CustomerProfile
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var txErr error
			output, attempted, txErr = uc.createOrReplayPaymentLinkTx(
				ctx,
				tx,
				input,
				resolved,
				evidence,
			)

			return txErr
		})
	})
	if err != nil {
		// Only the checkout repository's identity-constraint marker permits a
		// replay read. Identity, admission and unrelated persistence failures
		// must not turn into successful checkout responses.
		if errors.Is(err, repo.ErrPaymentLinkCheckoutCreateConflict) {
			return uc.replayPaymentLinkAfterConflict(ctx, input, resolved, attempted)
		}

		return CreateFromPaymentLinkOutput{}, err
	}

	return output, nil
}

func (uc *UseCase) createOrReplayPaymentLinkTx(
	ctx context.Context,
	tx repo.Tx,
	input CreateFromPaymentLinkInput,
	resolved paymentLinkResolvedCustomer,
	evidence *extmerchant.AdmissionEvidence,
) (CreateFromPaymentLinkOutput, model.CustomerProfile, error) {
	const op = "checkoutsessionuc.UseCase.createOrReplayPaymentLinkTx"

	merchantProfileQ := uc.merchantProfile.Tx(tx)
	customerProfileQ := uc.customerProfile.Tx(tx)
	sessionQ := uc.checkoutSession.Tx(tx)

	profile, err := merchantProfileQ.GetByID(ctx, input.Link.MerchantProfileID)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, model.CustomerProfile{}, fmt.Errorf("%s: load merchant profile: %w", op, err)
	}

	now := uc.clock.Now().UTC()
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
		return CreateFromPaymentLinkOutput{}, model.CustomerProfile{}, fmt.Errorf("%s: ensure customer profile: %w", op, err)
	}

	key := paymentLinkCheckoutIdentity(customer.ID, input.Link.RootLinkID, input.IdempotencyKey)
	existing, err := sessionQ.GetByMerchantIdempotencyKey(ctx, profile.ID, key)
	if err == nil {
		replayErr := assertPaymentLinkReplay(existing, input, customer.ID)
		if replayErr != nil {
			return CreateFromPaymentLinkOutput{}, customer, replayErr
		}

		return CreateFromPaymentLinkOutput{Session: existing, Result: CreateResultAlreadyExists}, customer, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return CreateFromPaymentLinkOutput{}, customer, fmt.Errorf("%s: lookup checkout by idempotency key: %w", op, err)
	}

	if evidence == nil {
		return CreateFromPaymentLinkOutput{}, customer, errPaymentLinkCreateAdmissionRequired
	}

	created, err := uc.createAdmittedPaymentLink(
		ctx,
		tx,
		input,
		customer.ID,
		key,
		*evidence,
	)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, customer, err
	}

	return CreateFromPaymentLinkOutput{Session: created, Result: CreateResultCreated}, customer, nil
}

func (uc *UseCase) createAdmittedPaymentLink(
	ctx context.Context,
	tx repo.Tx,
	input CreateFromPaymentLinkInput,
	customerID model.CustomerID,
	key string,
	evidence extmerchant.AdmissionEvidence,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionuc.UseCase.createAdmittedPaymentLink"

	merchantProfileQ := uc.merchantProfile.Tx(tx)
	merchantOutletQ := uc.merchantOutlet.Tx(tx)
	sessionQ := uc.checkoutSession.Tx(tx)

	profile, err := merchantProfileQ.LockByID(ctx, input.Link.MerchantProfileID)
	if err != nil {
		return model.CheckoutSession{}, fmt.Errorf("%s: lock merchant profile: %w", op, err)
	}

	if !profile.Status.IsActive() {
		return model.CheckoutSession{}, merchantNotActiveError(
			fmt.Errorf("%s: merchant profile status is %q", op, profile.Status),
		)
	}

	err = uc.requireOriginationEnabledJurisdiction(op, profile.Jurisdiction)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	outlet, err := merchantOutletQ.LockByID(ctx, input.Link.MerchantOutletID)
	if err != nil {
		return model.CheckoutSession{}, fmt.Errorf("%s: lock merchant outlet: %w", op, err)
	}

	err = uc.paymentLinkAdmission.RequireCurrent(
		ctx,
		tx,
		input.Link.ID,
		profile,
		outlet,
		evidence,
	)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	publicToken, err := model.GenerateCheckoutSessionToken(uc.random)
	if err != nil {
		return model.CheckoutSession{}, fmt.Errorf("%s: generate public token: %w", op, err)
	}

	returnURL := uc.checkoutURLs.Checkout(publicToken)
	if returnURL == "" {
		return model.CheckoutSession{}, cerr.InternalError(
			fmt.Errorf("%s: checkout public origin is not configured", op),
		)
	}

	now := uc.clock.Now().UTC()
	created, err := sessionQ.CreateFromPaymentLink(
		ctx,
		profile.ID,
		outlet.ID,
		input.Link.ID,
		key,
		key,
		publicToken,
		customerID,
		paymentLinkReturnDestination,
		returnURL,
		input.RequestedAmountMinor,
		input.Currency,
		now.Add(uc.ttl),
		now,
		now,
	)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	if created.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return model.CheckoutSession{}, cerr.InternalError(
			fmt.Errorf("%s: created session channel is %q", op, created.PurchaseChannel),
		)
	}

	return created, nil
}

type paymentLinkResolvedCustomer struct {
	ExternalCustomerID model.ExternalCustomerID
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

	if customerID.IsZero() || existing.CustomerID == nil || *existing.CustomerID != customerID {
		return checkoutCustomerIdentityConflictError(fmt.Errorf("%s: session belongs to another customer", op))
	}

	if existing.PurchaseChannel != model.PaymentLinkPurchaseChannel || existing.Origin != model.InternalCheckoutSessionOrigin {
		return paymentLinkCheckoutConflictError(fmt.Errorf("%s: checkout origin or channel changed on replay", op))
	}

	if existing.MerchantPaymentLinkID == nil || *existing.MerchantPaymentLinkID != input.Link.ID ||
		existing.MerchantProfileID != input.Link.MerchantProfileID || existing.MerchantOutletID != input.Link.MerchantOutletID {
		return paymentLinkCheckoutConflictError(fmt.Errorf("%s: source link attribution changed on replay", op))
	}

	if existing.RequestedAmountMinor != input.RequestedAmountMinor || existing.Currency != input.Currency {
		return paymentLinkCheckoutConflictError(fmt.Errorf("%s: financial terms changed on replay", op))
	}

	return nil
}

func (uc *UseCase) replayPaymentLinkAfterConflict(
	ctx context.Context,
	input CreateFromPaymentLinkInput,
	resolved paymentLinkResolvedCustomer,
	attempted model.CustomerProfile,
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.replayPaymentLinkAfterConflict"

	var session model.CheckoutSession

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			sessionQ := uc.checkoutSession.Conn(conn)
			customerProfileQ := uc.customerProfile.Conn(conn)

			customer, err := customerProfileQ.GetByExternalCustomerID(ctx, resolved.ExternalCustomerID)
			if err != nil {
				return fmt.Errorf("%s: resolve committed customer profile: %w", op, err)
			}

			if customer.ID.IsZero() || customer.ID != attempted.ID || customer.CreditOwnerID != attempted.CreditOwnerID ||
				customer.ExternalSubjectID != input.ExternalSubjectID || customer.Jurisdiction != attempted.Jurisdiction {
				return checkoutCustomerIdentityConflictError(fmt.Errorf("%s: authenticated customer binding changed on replay", op))
			}

			key := paymentLinkCheckoutIdentity(customer.ID, input.Link.RootLinkID, input.IdempotencyKey)
			existing, err := sessionQ.GetByMerchantIdempotencyKey(ctx, input.Link.MerchantProfileID, key)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return checkoutSessionCreateUnresolvedConflictError()
				}

				return err
			}

			if replayErr := assertPaymentLinkReplay(existing, input, customer.ID); replayErr != nil {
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

// paymentLinkCheckoutIdentity is both the merchant-local idempotency value
// and the internal order reference. Fixed-width UUIDs make the canonical
// identity unambiguous; the final, already-normalized client key is not cut.
func paymentLinkCheckoutIdentity(
	customerID model.CustomerID,
	rootID model.MerchantPaymentLinkID,
	clientKey string,
) string {
	identity := make([]byte, 0, len(paymentLinkIdempotencyPrefix)+len(customerID)+len(rootID)+len(clientKey))
	identity = append(identity, paymentLinkIdempotencyPrefix...)
	identity = append(identity, customerID[:]...)
	identity = append(identity, rootID[:]...)
	identity = append(identity, clientKey...)
	digest := sha256.Sum256(identity)

	return paymentLinkIdempotencyPrefix + hex.EncodeToString(digest[:])
}
