package checkoutsessionuc

import (
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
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

// CancelOutput returns the canceled session and the browser return target.
type CancelOutput struct {
	// Session is the canceled checkout session.
	Session model.CheckoutSession

	// ReturnURL is the pre-registered merchant URL with the checkout id and merchant state.
	ReturnURL string
}

func (i ConfirmInput) commandIdentity() uuid.UUID {
	if strings.TrimSpace(i.IdempotencyKey) == "" {
		return uuid.Nil
	}

	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl:checkout-confirm:"+i.CheckoutSessionID.String()+":"+i.ExternalCustomerID.String()+":"+i.IdempotencyKey))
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

// OfferInstallment is one installment in the projected schedule.
type OfferInstallment struct {
	// InstallmentOrder is the 1-based position in the schedule.
	InstallmentOrder int

	// DueAt is when the installment becomes payable.
	DueAt time.Time

	// PrincipalAmountMinor and BaseFeeAmountMinor are the frozen customer obligation components.
	PrincipalAmountMinor uint64
	BaseFeeAmountMinor   uint64

	// TotalAmountMinor is the full installment amount in minor currency units.
	TotalAmountMinor uint64
}

// Offer projects the checkout Decision economics for a bound customer.
//
// Internal risk reasons are never exposed. Reason, when set, contains only
// a customer-safe reason for the authenticated Payment Link projection.
type Offer struct {
	PointPlan model.PointActivationPlanSelection
	// Outcome reports whether BNPL can finance this checkout.
	Outcome OfferOutcome
	Reason  *CreditKindPreviewReason

	// CreditKind identifies the independent credit account used for this offer.
	CreditKind model.CreditKind

	// FinancingPlan is the immutable selected plan, not a label derived from count.
	FinancingPlan model.FinancingPlanPresentation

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

	// CustomerFinancingFeeAmountMinor is the sum of the frozen installment base fees.
	CustomerFinancingFeeAmountMinor uint64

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

	if err := model.ValidateMerchantTerminalChannel(i.PurchaseChannel); err != nil {
		return validationError("INVALID", "purchase_channel", "error.purchase_channel_invalid")
	}

	if i.MerchantTerminalID.IsZero() {
		return validationError("REQUIRED", "merchant_terminal_id", "error.merchant_terminal_id_required")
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

	if i.SepRetry != nil {
		if i.IdempotencyKey == "" {
			return validationError("REQUIRED", "idempotency_key", "validation.required")
		}

		return i.SepRetry.Validate()
	}

	return nil
}

// VerificationTypeSMSOTP identifies phone verification by an SMS one-time code.
const VerificationTypeSMSOTP = "sms_otp"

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

// CreditOption is one customer-facing financing choice on Hosted GET.
//
// Amounts are included only after the customer is bound. No Decision is created
// by listing options.
type CreditOption struct {
	PointPlan                     model.PointActivationPlanSelection
	PlanDisplayName               string
	PreviewFinancedAmountMinor    *uint64
	PreviewDownPaymentAmountMinor *uint64
	CreditKind                    model.CreditKind
	Available                     bool
	Reason                        *CreditKindPreviewReason
	RemainingAmountMinor          uint64
	SpendableAmountMinor          uint64
	PurchaseAllowed               bool
	FinancingPlan                 model.FinancingPlanPresentation
	InstallmentCount              int
}

func (i ReturnExternalInput) validate() error {
	return validateCheckoutSessionToken(i.Token)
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

	if i.SepRetry != nil {
		if i.IdempotencyKey == "" {
			return validationError("REQUIRED", "idempotency_key", "validation.required")
		}
		return i.SepRetry.Validate()
	}

	return nil
}

func validateCheckoutSessionToken(token model.CheckoutSessionToken) error {
	if err := token.Validate(); err != nil {
		return checkoutSessionTokenInvalidError(err)
	}

	return nil
}
