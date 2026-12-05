package checkoutsessionuc

import (
	"math"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/otpcode"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// CreateResult identifies how a checkout session create completed.
type CreateResult string

const (
	// CreateResultCreated indicates a new checkout session was persisted.
	CreateResultCreated CreateResult = "created"

	// CreateResultAlreadyExists indicates an idempotent replay returned the existing session.
	CreateResultAlreadyExists CreateResult = "already_exists"
)

// OfferOutcome is the merchant/customer-facing financing result.
//
// Persisted domain outcomes include a conditional (partial financing) value.
// It is presented as approved here; risk reason codes are never projected.
type OfferOutcome string

const (
	// ApprovedOfferOutcome indicates BNPL can finance the checkout.
	ApprovedOfferOutcome OfferOutcome = "approved"

	// DeniedOfferOutcome indicates BNPL cannot finance the checkout.
	DeniedOfferOutcome OfferOutcome = "denied"
)

// CheckoutSessionRequest carries the merchant-supplied terms shared by the
// external and internal create paths.
type CheckoutSessionRequest struct {
	// ExternalMerchantID is the authenticated merchant identity.
	ExternalMerchantID model.ExternalMerchantID

	// ExternalOutletID addresses the merchant storefront this checkout belongs to.
	ExternalOutletID model.ExternalOutletID

	// MerchantOrderID is the merchant-owned business order reference.
	MerchantOrderID string

	// IdempotencyKey identifies this create request for the merchant. When empty
	// it defaults to MerchantOrderID for backward compatibility during the
	// transition to caller-supplied keys.
	IdempotencyKey string

	// CustomerReference is optional merchant-owned correlation data. It is
	// never used to resolve a customer identity.
	CustomerReference string

	// ReturnDestination names a pre-registered merchant return destination.
	ReturnDestination string

	// MerchantState is opaque merchant correlation data echoed on browser return.
	MerchantState string

	// RequestedAmountMinor is the checkout amount in minor currency units.
	RequestedAmountMinor uint64

	// Currency is the currency of RequestedAmountMinor.
	Currency model.Currency

	// CreditKind is unused on Partner Create (selection is Partner
	// SelectCreditKind). Kept on the shared request struct for internal
	// callers; empty leaves checkout_sessions.credit_kind unset.
	CreditKind model.CreditKind
}

// EffectiveIdempotencyKey returns the create idempotency key, falling back to
// MerchantOrderID when the caller did not supply one.
func (r CheckoutSessionRequest) EffectiveIdempotencyKey() string {
	if r.IdempotencyKey != "" {
		return r.IdempotencyKey
	}

	return r.MerchantOrderID
}

// CreatePartnerInput carries an external merchant hosted-handoff request.
//
// It deliberately has no customer field. An external merchant can never name a
// BNPL customer; Partner Create resolves the Merchant-asserted verified phone
// through Identity and prepares the offer. Hosted OTP happens later and proves
// possession / authorizes that exact offer generation.
type CreatePartnerInput struct {
	CheckoutSessionRequest

	// CustomerPhone is the raw merchant-asserted customer phone. Accepted format
	// is determined by MerchantProfile.Jurisdiction after the merchant profile
	// is loaded; this field is not yet canonical. It is canonicalized, then
	// encrypted at rest, and later proven by OTP on the hosted page.
	CustomerPhone string
}

// CreatePartnerOutput returns the merchant-safe hosted handoff.
//
// Offer is populated only when the snapshotted offer_preparation_mode is
// on_create and preparation produced a durable Decision. Merchants configured
// for on_start receive handoff metadata without offer economics.
type CreatePartnerOutput struct {
	// Result reports whether the session was created or replayed.
	Result CreateResult

	// Session is the persisted checkout session.
	Session model.CheckoutSession

	// CheckoutURL is the hosted BNPL page the merchant redirects the browser to.
	CheckoutURL string

	// Offer is set only when a prior selection already prepared a Decision
	// (idempotent replay). Partner Create itself does not prepare offers.
	Offer *Offer

	// CreditKinds is the merchant-safe dual-kind eligibility preview.
	CreditKinds []CreditKindPreview
}

// StartInput carries an authenticated customer's request to evaluate a checkout.
type StartInput struct {
	// CheckoutSessionID identifies the hosted checkout being started.
	CheckoutSessionID model.CheckoutSessionID

	// ExternalCustomerID is the authenticated customer identity.
	ExternalCustomerID model.ExternalCustomerID
}

// StartOutput returns the evaluated checkout state and offer.
type StartOutput struct {
	// Session is the checkout session after evaluation.
	Session model.CheckoutSession

	// Offer is the financing projection for the bound customer.
	Offer Offer
}

// GetPartnerStatusInput carries a merchant status poll.
type GetPartnerStatusInput struct {
	// CheckoutSessionToken is the public token of the checkout being polled.
	CheckoutSessionToken model.CheckoutSessionToken

	// ExternalMerchantID is the authenticated merchant identity.
	ExternalMerchantID model.ExternalMerchantID

	// MerchantOutletID is the authenticated terminal's outlet. Required: a
	// credential for Outlet A must not read Outlet B checkouts.
	MerchantOutletID model.MerchantOutletID
}

// GetPartnerStatusOutput is the authoritative merchant inquiry projection.
//
// It never includes customer credit, installment offers, provider selection,
// or Financial Core payment identifiers.
type GetPartnerStatusOutput struct {
	// CheckoutSessionToken is the merchant-visible checkout identifier.
	CheckoutSessionToken model.CheckoutSessionToken

	// MerchantOrderID is the merchant-owned order reference.
	MerchantOrderID string

	// Status is the effective merchant-facing checkout status. Open sessions
	// past expires_at are projected as expired without a write.
	Status model.CheckoutSessionStatus

	// AmountMinor is the checkout requested amount in minor units.
	AmountMinor uint64

	// Currency is the checkout currency.
	Currency model.Currency

	// VerificationDeadlineAt is set when Status is verify_pending.
	VerificationDeadlineAt *time.Time

	// VerifiedAt is set when Status is verified_by_merchant.
	VerifiedAt *time.Time
}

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

// CancelByTokenInput carries a browser cancellation using the public token.
type CancelByTokenInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
}

// CancelOutput returns the canceled session and the browser return target.
type CancelOutput struct {
	// Session is the canceled checkout session.
	Session model.CheckoutSession

	// ReturnURL is the pre-registered merchant URL with the checkout id and merchant state.
	ReturnURL string
}

// ConfirmInput carries an authenticated customer's Confirm & Pay request.
//
// Decision and Contract identifiers are never supplied by the client; Confirm
// reads them from the CheckoutSession. EvaluationGeneration is the offer version
// the customer actually saw (returned by /start) and must match the session.
type ConfirmInput struct {
	// CheckoutSessionID identifies the hosted checkout being confirmed.
	CheckoutSessionID model.CheckoutSessionID

	// ExternalCustomerID is the authenticated customer identity.
	ExternalCustomerID model.ExternalCustomerID

	// TenantID optionally identifies the Financial Core tenant when supplied by
	// a trusted gateway caller. Token-based Confirm leaves both scope fields zero.
	TenantID model.TenantID

	// ContextID optionally identifies the Financial Core context when supplied
	// by a trusted gateway caller.
	ContextID model.ContextID

	// EvaluationGeneration is the offer/evaluation version presented to the customer.
	EvaluationGeneration int
}

// ConfirmOutput returns the linked contract and payment continuation data, or a
// reconfirm payload when the presented offer version is stale.
type ConfirmOutput struct {
	// ReconfirmRequired is true when the customer confirmed a stale offer.
	// No Contract is created; Offer holds the refreshed terms to present.
	ReconfirmRequired bool

	// Session is the checkout session after the confirm attempt.
	Session model.CheckoutSession

	// Offer is set when ReconfirmRequired is true.
	Offer Offer

	// Contract is the created or idempotently reused contract.
	Contract model.Contract

	// PaymentRequired reports whether the customer must complete a customer
	// payment action before the checkout can complete.
	PaymentRequired bool

	// PaymentAttempt is present when PaymentRequired is true.
	PaymentAttempt model.PaymentAttempt

	// Payment carries internal payment continuation details used by the REST
	// adapter to project redirect_url and expires_at. Callers must not expose
	// Financial Core identifiers from this value on public boundaries.
	Payment contractuc.CheckoutPaymentOutput
}

// GetReturnInput carries a customer's request for the browser-return projection.
type GetReturnInput struct {
	// CheckoutSessionID identifies the checkout the customer is returning from.
	CheckoutSessionID model.CheckoutSessionID

	// ExternalCustomerID is the authenticated customer identity.
	ExternalCustomerID model.ExternalCustomerID
}

// GetReturnOutput is the customer-facing browser-return projection.
//
// ReturnURL carries only checkout_session_id and the opaque merchant state.
// It never encodes payment truth; merchants must confirm outcomes through the
// status endpoint.
type GetReturnOutput struct {
	// Session is the checkout session the customer is bound to.
	Session model.CheckoutSession

	// ReturnURL is the pre-registered merchant URL with checkout_session_id and state.
	ReturnURL string
}

// ExpireDueOpenSessionsOutput reports how many open sessions one expiry sweep closed.
type ExpireDueOpenSessionsOutput struct {
	// ExpiredCount is the number of sessions transitioned to expired.
	ExpiredCount int
}

// UpsertReturnDestinationInput registers a browser return destination for the
// authenticated Partner outlet only.
type UpsertReturnDestinationInput struct {
	ExternalMerchantID model.ExternalMerchantID
	ExternalOutletID   model.ExternalOutletID
	MerchantOutletID   model.MerchantOutletID
	DestinationName    string
	ReturnURL          string

	// Enabled is optional. Nil preserves the stored value on update and defaults
	// to true on create, so omitting it never silently disables a destination.
	Enabled *bool
}

// UpsertReturnDestinationOutput returns the persisted return destination.
type UpsertReturnDestinationOutput struct {
	Destination model.MerchantReturnDestination
}

// OfferInstallment is one installment in the projected schedule.
type OfferInstallment struct {
	// InstallmentOrder is the 1-based position in the schedule.
	InstallmentOrder int

	// DueAt is when the installment becomes payable.
	DueAt time.Time

	// TotalAmountMinor is the full installment amount in minor currency units.
	TotalAmountMinor uint64
}

// Offer projects the checkout Decision economics for a bound customer.
//
// Risk reason codes are intentionally absent: a denied outcome reports that
// financing is unavailable without explaining why.
type Offer struct {
	// Outcome reports whether BNPL can finance this checkout.
	Outcome OfferOutcome

	// CreditKind identifies the independent credit account used for this offer.
	CreditKind model.CreditKind

	// RepaymentPlan identifies the installment arrangement derived from the
	// governing Checkout Policy. Empty for monthly credit.
	RepaymentPlan model.RepaymentPlanKind

	// AvailableCreditMinor is the evaluation-time available credit in minor units.
	AvailableCreditMinor uint64

	// ExposeAvailableCredit controls whether Partner responses may include
	// AvailableCreditMinor for a denied offer. Approved offers always expose it.
	// Denied offers expose it only for capacity shortfalls (insufficient
	// available credit), never for policy/eligibility rejections.
	ExposeAvailableCredit bool

	// RequestedAmountMinor is the merchant-requested amount in minor units.
	RequestedAmountMinor uint64

	// ApprovedFinancedAmountMinor is the financed amount BNPL approved in minor units.
	ApprovedFinancedAmountMinor uint64

	// RequiredDownPaymentAmountMinor is the amount the customer must fund up front.
	RequiredDownPaymentAmountMinor uint64

	// Currency is the currency of all monetary fields.
	Currency model.Currency

	// OfferExpiresAt is when the offer stops being acceptable.
	OfferExpiresAt *time.Time

	// InstallmentCount is the number of installments in the approved schedule.
	InstallmentCount int

	// PayableNowAmountMinor is the amount payable immediately in minor units.
	PayableNowAmountMinor uint64

	// TotalPayableAmountMinor is the total payable amount in minor units.
	TotalPayableAmountMinor uint64

	// Installments lists the projected schedule.
	Installments []OfferInstallment

	// CheckoutAction tells the client how an approved offer is confirmed.
	CheckoutAction *decisionuc.CheckoutAction
}

func (r CheckoutSessionRequest) validate() error {
	if r.ExternalMerchantID.IsZero() {
		return merchantIDRequiredError()
	}

	if r.ExternalOutletID.IsZero() {
		return outletIDRequiredError()
	}

	if r.MerchantOrderID == "" {
		return merchantOrderIDRequiredError()
	}

	if len(r.MerchantOrderID) > model.MaxCheckoutSessionMerchantOrderIDLength {
		return merchantOrderIDTooLongError()
	}

	if len(r.CustomerReference) > model.MaxCheckoutSessionCustomerReferenceLength {
		return customerReferenceTooLongError()
	}

	if err := returndestination.ValidateDestinationName(r.ReturnDestination); err != nil {
		return mapDestinationNameError(err, "return_destination")
	}

	if len(r.MerchantState) > model.MaxCheckoutSessionMerchantStateLength {
		return merchantStateTooLongError()
	}

	if r.RequestedAmountMinor == 0 {
		return requestedAmountRequiredError()
	}

	if r.RequestedAmountMinor > math.MaxInt64 {
		return requestedAmountOutOfRangeError()
	}

	if !r.Currency.IsValid() {
		return currencyInvalidError()
	}

	if r.CreditKind != "" && !r.CreditKind.IsValid() {
		return validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	return nil
}

func (i CreatePartnerInput) validate() error {
	if err := i.CheckoutSessionRequest.validate(); err != nil {
		return err
	}

	if i.CustomerPhone == "" {
		return customerPhoneRequiredError()
	}

	if len(i.CustomerPhone) > model.MaxCustomerPhoneLength {
		return customerPhoneInvalidError()
	}

	// Jurisdiction-specific syntax and canonicalization run after
	// MerchantProfile.Jurisdiction is known (createOrReplaySessionTx).

	return nil
}

func (i StartInput) validate() error {
	if i.CheckoutSessionID.IsZero() {
		return checkoutSessionIDRequiredError()
	}

	if i.ExternalCustomerID.IsZero() {
		return externalCustomerIDRequiredError()
	}

	return nil
}

func (i ConfirmInput) validate() error {
	if i.CheckoutSessionID.IsZero() {
		return checkoutSessionIDRequiredError()
	}

	if i.ExternalCustomerID.IsZero() {
		return externalCustomerIDRequiredError()
	}

	if i.EvaluationGeneration < 1 {
		return validationError(
			"REQUIRED",
			"evaluation_generation",
			"error.evaluation_generation_required",
		)
	}

	return nil
}

// VerificationTypeSMSOTP identifies phone verification by an SMS one-time code.
const VerificationTypeSMSOTP = "sms_otp"

// GetExternalInput carries the hosted page read of an external checkout.
type GetExternalInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
}

func (i GetExternalInput) validate() error {
	return validateCheckoutSessionToken(i.Token)
}

// ExternalVerification describes how the customer proves the checkout phone.
type ExternalVerification struct {
	// Type is the verification method, currently always VerificationTypeSMSOTP.
	Type string

	// Destination is the masked phone the code is delivered to.
	Destination string
}

// GetExternalOutput is the read-only hosted checkout projection.
//
// For a prepared open checkout it includes the safe purchase offer the customer
// must see before Continue → START. It never includes the full phone, internal
// identifiers, customer ids, available_credit_minor, or customer_reference.
type GetExternalOutput struct {
	// Token is the public checkout identifier.
	Token model.CheckoutSessionToken

	// Status is the effective status. Open sessions past expires_at are
	// projected as expired without a write.
	Status model.CheckoutSessionStatus

	// MerchantDisplayName is the merchant's public trade name.
	MerchantDisplayName string

	// AmountMinor is the requested checkout amount in minor units.
	AmountMinor uint64

	// Currency is the checkout currency.
	Currency model.Currency

	// EvaluationGeneration is the offer version Hosted START/Confirm must echo.
	EvaluationGeneration int

	// CreditKind is the Partner-selected financing kind when set. Empty before
	// Partner SelectCreditKind. Hosted surfaces must never accept a browser
	// override of this value.
	CreditKind model.CreditKind

	// SupportedCreditKinds are enabled products for this merchant only,
	// never a representation of the customer's credit balances.
	SupportedCreditKinds []model.CreditKind

	// Offer is the persisted financing projection when a Decision is linked.
	// Nil when preparation has not produced a projectable offer yet.
	Offer *Offer

	// Verification describes the phone possession proof step (mask only).
	Verification ExternalVerification

	// ExpiresAt is when the open handoff stops being usable.
	ExpiresAt time.Time
}

// ReturnExternalInput carries the hosted browser-return navigation request.
type ReturnExternalInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
}

func (i ReturnExternalInput) validate() error {
	return validateCheckoutSessionToken(i.Token)
}

// ReturnExternalOutput carries the server-built merchant return URL.
//
// RedirectURL is constructed only from the persisted ReturnURL and safe query
// parameters (public token, optional merchant state). Callers must never treat
// browser arrival at this URL as payment or fulfillment authority.
type ReturnExternalOutput struct {
	// RedirectURL is the absolute merchant return destination.
	RedirectURL string
}

// StartExternalInput carries the hosted customer checkout-preparation request.
//
// When the offer was already prepared (on_create, or a prior START),
// EvaluationGeneration must match the value returned by GET.
//
// When the offer is still deferred (on_start, first START), EvaluationGeneration
// may be zero: START prepares the offer and returns both the Offer and
// evaluation_generation. START never issues or sends OTP.
type StartExternalInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken

	// EvaluationGeneration is the offer version presented by GET, or zero when
	// the client has not yet seen a prepared offer (deferred preparation).
	EvaluationGeneration int
}

func (i StartExternalInput) validate() error {
	if err := validateCheckoutSessionToken(i.Token); err != nil {
		return err
	}

	if i.EvaluationGeneration < 0 {
		return validationError(
			"INVALID",
			"evaluation_generation",
			"error.evaluation_generation_invalid",
		)
	}

	return nil
}

// StartExternalOutput returns the prepared offer for Hosted Checkout.
//
// Offer is always included when preparation succeeded so the customer can
// review terms before requesting OTP (especially after deferred on_start
// preparation). START never issues or sends OTP.
type StartExternalOutput struct {
	// Session is the checkout session after offer preparation.
	Session model.CheckoutSession

	// EvaluationGeneration is the authoritative offer version.
	EvaluationGeneration int

	// Offer is the financing terms bound to EvaluationGeneration.
	Offer Offer

	// ReconfirmRequired is true when the client presented a stale generation for
	// the same credit product. The response still carries the authoritative
	// generation and offer so the client can refresh without a hard Conflict.
	// Legitimate product selection that itself advances the generation returns
	// false with the new offer.
	ReconfirmRequired bool
}

// ConfirmExternalInput carries the hosted external Confirm & Pay request.
type ConfirmExternalInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken

	// OTP is the six-digit code the customer received by SMS.
	OTP string

	// EvaluationGeneration is the offer version presented to the customer.
	EvaluationGeneration int
}

func (i ConfirmExternalInput) validate() error {
	if err := validateCheckoutSessionToken(i.Token); err != nil {
		return err
	}

	if i.OTP == "" {
		return checkoutOTPRequiredError()
	}

	if !otpcode.IsWellFormed(i.OTP) {
		return checkoutOTPInvalidError(nil)
	}

	if i.EvaluationGeneration < 1 {
		return validationError(
			"REQUIRED",
			"evaluation_generation",
			"error.evaluation_generation_required",
		)
	}

	return nil
}

func validateCheckoutSessionToken(token model.CheckoutSessionToken) error {
	if err := token.Validate(); err != nil {
		return checkoutSessionTokenInvalidError(err)
	}

	return nil
}
