package checkoutsessionrs

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantterminal"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

func serCancel(c *gin.Context, output checkoutsessionuc.CancelOutput) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutSessionCanceled,
		serdser.SuccessMessageCheckoutSessionCanceled,
		checkoutprojection.CancelResponse(output),
	)
}

// hostedConfirmationStatusResponse is the privacy-safe hosted confirmation poll.
type hostedConfirmationStatusResponse struct {
	Payment               *checkoutprojection.PaymentSchema           `json:"payment,omitempty"`
	CheckoutSessionToken  string                                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status                string                                      `json:"status" example:"processing"`
	ConfirmationStatus    string                                      `json:"confirmation_status" example:"processing" enums:"not_started,processing,payment_action_required,payment_processing,reconfirm_required,retry_available,awaiting_merchant_verification,cancellation_pending,completed,needs_attention,canceled,expired,unavailable"`
	NextAction            string                                      `json:"next_action" example:"wait" enums:"none,wait,resume_payment,wait_payment_result,retry_payment,reconfirm,show_success,complete_hosted_return,show_cancellation_pending,show_pending_review,show_canceled,show_expired,show_unavailable,start_confirm"`
	RetryPaymentAvailable bool                                        `json:"payment_retry_available"`
	SepRetry              *checkoutprojection.SepRetryCandidateSchema `json:"sep_retry,omitempty"`
	ReplacementCreated    bool                                        `json:"replacement_attempt_created,omitempty"`
	RetryAfterSeconds     *int                                        `json:"retry_after_seconds,omitempty" example:"3"`
	OTPNextIssueAt        *time.Time                                  `json:"otp_next_issue_at,omitempty" example:"2026-10-18T12:02:00Z"`
	OTPAvailability       string                                      `json:"otp_availability,omitempty" example:"consumed_wait" enums:"awaiting_entry,consumed_wait,locked,request_available,issuance_blocked,not_applicable"`
}

func toHostedConfirmationStatusResponse(
	ctx context.Context,
	output checkoutsessionuc.GetExternalConfirmationStatusOutput,
) hostedConfirmationStatusResponse {
	return hostedConfirmationStatusResponse{
		Payment:               checkoutprojection.Payment(output.Payment),
		CheckoutSessionToken:  output.Token.String(),
		Status:                string(output.Status),
		ConfirmationStatus:    output.ConfirmationStatus,
		NextAction:            output.NextAction,
		RetryPaymentAvailable: output.NextAction == checkoutsessionuc.ConfirmationNextActionRetryPayment,
		SepRetry:              checkoutprojection.ProjectSepRetryCandidate(ctx, output.SepRetryPredecessor),
		ReplacementCreated:    output.ReplacementCreated,
		RetryAfterSeconds:     output.RetryAfterSeconds,
		OTPNextIssueAt:        output.OTPNextIssueAt,
		OTPAvailability:       output.OTPAvailability,
	}
}

// hostedExternalMerchantResponse is the merchant identity shown on the hosted page.
type hostedExternalMerchantResponse struct {
	DisplayName string `json:"display_name" example:"Example Shop"`
}

// hostedExternalVerificationResponse tells the page how the customer proves the
// checkout phone. destination is masked; the full phone is never returned.
type hostedExternalVerificationResponse struct {
	Type        string `json:"type" enums:"sms_otp" example:"sms_otp"`
	Destination string `json:"destination" example:"0912***4567"`
}

// hostedExternalGetResponse projects prepared terms without exposing customer
// ids, internal checkout UUID, or the full phone number.
type hostedExternalGetResponse struct {
	CheckoutSessionToken string                                        `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus                   `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	Merchant             hostedExternalMerchantResponse                `json:"merchant"`
	AmountMinor          uint64                                        `json:"amount_minor" example:"120000000"`
	Currency             model.Currency                                `json:"currency" example:"IRR"`
	EvaluationGeneration int                                           `json:"evaluation_generation" example:"1"`
	PreferredCreditKind  model.CreditKind                              `json:"preferred_credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	DefaultCreditKind    model.CreditKind                              `json:"default_credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	SelectedCreditKind   model.CreditKind                              `json:"selected_credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	CreditOptions        []checkoutprojection.HostedCreditOptionSchema `json:"credit_options,omitempty"`
	Offer                *checkoutprojection.HostedOfferSchema         `json:"offer,omitempty"`
	Verification         hostedExternalVerificationResponse            `json:"verification"`
	ExpiresAt            time.Time                                     `json:"expires_at"`
}

// hostedExternalConfirmRequest carries the verification code and the offer
// version the customer saw. The customer, tenant and context are never accepted
// from the client.
type hostedExternalConfirmRequest struct {
	// EvaluationGeneration is the offer version returned by GET / selection.
	EvaluationGeneration int `json:"expected_evaluation_generation" binding:"required,min=1" example:"1"`

	// OTP is the six-digit code delivered by SMS. Format is enforced by the use case.
	OTP      string                              `json:"otp_code" binding:"required" example:"123456"`
	SepRetry *checkoutprojection.SepRetryRequest `json:"sep_retry,omitempty"`
}

// hostedExternalConfirmResponse mirrors confirmResponse but addresses the
// checkout by its public token instead of the internal UUID. Offer uses the
// credit-safe hosted projection (no available_credit_minor).
type hostedExternalConfirmResponse struct {
	CheckoutSessionToken string                                `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus           `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	ReconfirmRequired    bool                                  `json:"reconfirm_required" example:"false"`
	EvaluationGeneration int                                   `json:"evaluation_generation" example:"2"`
	Offer                *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
	Contract             *confirmContractResponse              `json:"contract,omitempty"`
	PaymentRequired      bool                                  `json:"payment_required" example:"true"`
	RedirectURL          string                                `json:"redirect_url,omitempty" example:"https://pay.example/session/abc"`
	ExpiresAt            string                                `json:"expires_at,omitempty" example:"2026-08-09T12:30:00Z"`
	Payment              *checkoutprojection.PaymentSchema     `json:"payment,omitempty"`
}

func toHostedExternalGetResponse(output checkoutsessionuc.GetExternalOutput) hostedExternalGetResponse {
	resp := hostedExternalGetResponse{
		CheckoutSessionToken: output.Token.String(),
		Status:               output.Status,
		Merchant:             hostedExternalMerchantResponse{DisplayName: output.MerchantDisplayName},
		AmountMinor:          output.AmountMinor,
		Currency:             output.Currency,
		EvaluationGeneration: output.EvaluationGeneration,
		PreferredCreditKind:  output.PreferredCreditKind,
		DefaultCreditKind:    output.DefaultCreditKind,
		SelectedCreditKind:   output.SelectedCreditKind,
		Verification: hostedExternalVerificationResponse{
			Type:        output.Verification.Type,
			Destination: output.Verification.Destination,
		},
		ExpiresAt: output.ExpiresAt,
	}

	if len(output.CreditOptions) > 0 {
		options := make([]checkoutprojection.HostedCreditOptionSchema, 0, len(output.CreditOptions))
		for _, option := range output.CreditOptions {
			options = append(options, checkoutprojection.HostedCreditOption(option))
		}

		resp.CreditOptions = options
	}

	if output.Offer != nil {
		safe := checkoutprojection.HostedOffer(*output.Offer)
		resp.Offer = &safe
	}

	return resp
}

func toHostedExternalConfirmResponse(output checkoutsessionuc.ConfirmOutput) hostedExternalConfirmResponse {
	base := toConfirmResponse(output)

	var offer *checkoutprojection.HostedOfferSchema
	if output.Offer.Outcome != "" {
		safe := checkoutprojection.HostedOffer(output.Offer)
		offer = &safe
	}

	return hostedExternalConfirmResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               base.Status,
		ReconfirmRequired:    base.ReconfirmRequired,
		EvaluationGeneration: base.EvaluationGeneration,
		Offer:                offer,
		Contract:             base.Contract,
		PaymentRequired:      base.PaymentRequired,
		Payment:              base.Payment,
		RedirectURL:          base.RedirectURL,
		ExpiresAt:            base.ExpiresAt,
	}
}

type hostedExternalOTPRequest struct {
	EvaluationGeneration int                                 `json:"expected_evaluation_generation" binding:"required,min=1" example:"1"`
	SepRetry             *checkoutprojection.SepRetryRequest `json:"sep_retry,omitempty"`
}

// hostedExternalOTPResponse is the privacy-safe OTP issuance result.
type hostedExternalOTPResponse struct {
	CheckoutSessionToken string                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus `json:"status" enums:"open,confirming,processing"`
	EvaluationGeneration int                         `json:"evaluation_generation" example:"1"`
	OTPSent              bool                        `json:"otp_sent" example:"true"`
	OTPExpiresAt         *time.Time                  `json:"otp_expires_at,omitempty"`
	OTPNextIssueAt       *time.Time                  `json:"otp_next_issue_at,omitempty" example:"2026-10-20T12:02:00Z"`
	OTPAvailability      string                      `json:"otp_availability,omitempty" example:"awaiting_entry" enums:"awaiting_entry,consumed_wait,locked,request_available,issuance_blocked,not_applicable"`
}

func toHostedExternalOTPResponse(
	output checkoutsessionuc.RequestExternalOTPOutput,
) hostedExternalOTPResponse {
	return hostedExternalOTPResponse{
		CheckoutSessionToken: output.Token.String(),
		Status:               output.Status,
		EvaluationGeneration: output.EvaluationGeneration,
		OTPSent:              output.OTPSent,
		OTPExpiresAt:         output.OTPExpiresAt,
		OTPNextIssueAt:       output.OTPNextIssueAt,
		OTPAvailability:      output.OTPAvailability,
	}
}

func toSelectSelectionResponse(output checkoutsessionuc.SelectSelectionOutput) selectSelectionResponse {
	resp := selectSelectionResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		SelectedCreditKind:   output.Session.SelectedCreditKind,
		EvaluationGeneration: output.EvaluationGeneration,
		ExpiresAt:            output.Session.ExpiresAt,
	}

	if output.Offer.Outcome != "" {
		safe := checkoutprojection.HostedOffer(output.Offer)
		resp.Offer = &safe
	}

	return resp
}

// createPartnerRequest is the external merchant create body.
//
// There is deliberately no customer field. customer_reference is optional
// merchant correlation only. customer_phone is required; BNPL encrypts it and
// resolves it through Identity during Partner Create. Hosted OTP is a later
// possession/transaction-authorization step and does not establish the mapping.
//
// return_destination is a symbolic name registered during merchant onboarding.
// Arbitrary return URLs are never accepted.
type createPartnerRequest struct {
	// OutletID is the Merchant-owned selling point. The authenticated terminal
	// outlet is authoritative; a mismatched body value is rejected.
	OutletID        model.ExternalOutletID `json:"external_outlet_id" binding:"required" format:"uuid"`
	MerchantOrderID string                 `json:"merchant_order_id" binding:"required,max=256" maxLength:"256"`
	// Distinct idempotency keys allow a new attempt after a terminal checkout.
	IdempotencyKey    string `json:"idempotency_key" binding:"max=256" maxLength:"256"`
	CustomerReference string `json:"customer_reference" binding:"max=256" maxLength:"256"`
	// CustomerPhone is the merchant-asserted customer phone. Its accepted format
	// is determined by MerchantProfile.Jurisdiction in Core. REST does not
	// TrimSpace or apply country-specific rules; max length is a generic bound.
	CustomerPhone string `json:"customer_phone_number" binding:"required,max=32" maxLength:"32" example:"+989121234567"`
	// ReturnDestination is a pre-registered lowercase kebab-case symbolic name
	// matching ^[a-z0-9]+(-[a-z0-9]+)*$ (1..64).
	// NOTE: swag v1.16 does not emit a machine-readable pattern field from tags;
	// the regex is documented here and enforced by Core/UseCase/DB.
	ReturnDestination string `json:"return_destination_name" binding:"required,max=64" maxLength:"64" minLength:"1"`
	// MerchantState is optional opaque correlation; empty is valid.
	MerchantState        string         `json:"merchant_state" binding:"max=256" maxLength:"256"`
	RequestedAmountMinor uint64         `json:"requested_amount_minor" binding:"required,min=1"`
	Currency             model.Currency `json:"currency" binding:"required"`
}

type partnerCreateResponse struct {
	// CheckoutSessionToken is the public opaque token (cs_<64 hex>), not the internal UUID.
	CheckoutSessionToken string                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	CheckoutURL          string                      `json:"checkout_url"`
	PurchaseChannel      model.PurchaseChannel       `json:"purchase_channel" enums:"online,pos"`
	// EvaluationGeneration starts at 1. Customer selection (not Partner
	// preference) fences mutations with this value.
	EvaluationGeneration int       `json:"evaluation_generation" example:"1"`
	ExpiresAt            time.Time `json:"expires_at"`
}

type selectCreditKindRequest struct {
	// CreditKind is the advisory merchant preference only.
	CreditKind model.CreditKind `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
}

type selectCreditKindResponse struct {
	CheckoutSessionToken string                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	PreferredCreditKind  model.CreditKind            `json:"preferred_credit_kind" enums:"pay_in_installments,pay_next_month"`
	EvaluationGeneration int                         `json:"evaluation_generation" example:"1"`
	ExpiresAt            time.Time                   `json:"expires_at"`
}

type selectSelectionRequest struct {
	CreditKind                   model.CreditKind `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	ExpectedEvaluationGeneration int              `json:"expected_evaluation_generation" binding:"required,min=1" example:"1"`
}

type selectSelectionResponse struct {
	CheckoutSessionToken string                                `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus           `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	SelectedCreditKind   model.CreditKind                      `json:"selected_credit_kind" enums:"pay_in_installments,pay_next_month"`
	EvaluationGeneration int                                   `json:"evaluation_generation" example:"1"`
	ExpiresAt            time.Time                             `json:"expires_at"`
	Offer                *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
}

// statusResponse is the authoritative merchant inquiry projection.
//
// It never includes customer credit, installment offer details, provider
// selection, or Financial Core payment identifiers.
type statusResponse struct {
	CheckoutSessionToken   string                          `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	MerchantOrderID        string                          `json:"merchant_order_id"`
	Status                 model.CheckoutSessionStatus     `json:"status" enums:"open,confirming,processing,verify_pending,completed,cancellation_pending,canceled,expired,unavailable"`
	AmountMinor            uint64                          `json:"amount_minor" example:"120000000"`
	Currency               model.Currency                  `json:"currency" example:"IRR"`
	VerificationDeadlineAt *time.Time                      `json:"verification_deadline_at,omitempty"`
	CompletedAt            *time.Time                      `json:"completed_at,omitempty"`
	CompletionMethod       *model.CheckoutCompletionMethod `json:"completion_method,omitempty" enums:"merchant_verified,automatic"`
	VerifiedAt             *time.Time                      `json:"verified_at,omitempty"`
}

// verifyByMerchantRequest is the partner Verify body.
type verifyByMerchantRequest struct {
	MerchantOrderID string `json:"merchant_order_id" binding:"required,max=256" maxLength:"256"`
}

type verifyByMerchantResponse struct {
	CheckoutSessionToken string                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	MerchantOrderID      string                      `json:"merchant_order_id"`
	Status               model.CheckoutSessionStatus `json:"status" enums:"completed"`
	VerifiedAt           time.Time                   `json:"verified_at"`
}

// confirmRequest carries the offer version (evaluation_generation) the customer
// actually saw. Provider/PSP selection is never accepted from the client.
type confirmRequest struct {
	// EvaluationGeneration is the offer version returned by start (or by a
	// previous reconfirm_required response). A stale value never creates a
	// contract or payment; Confirm returns a refreshed offer instead.
	EvaluationGeneration int `json:"expected_evaluation_generation" binding:"required,min=1" example:"1"`
}

type confirmContractResponse struct {
	ID     uuid.UUID            `json:"id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	Status model.ContractStatus `json:"status" example:"payment_pending"`
}

// confirmResponse is either a confirmed checkout (reconfirm_required false) or a
// reconfirm prompt (reconfirm_required true, refreshed offer, no contract).
//
// When payment_required is true, redirect_url and expires_at are the only
// customer-action continuation fields. Financial Core / PSP identifiers are
// never exposed on this public boundary.
type confirmResponse struct {
	CheckoutSessionID    uuid.UUID                         `json:"checkout_session_id" format:"uuid"`
	Status               model.CheckoutSessionStatus       `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	ReconfirmRequired    bool                              `json:"reconfirm_required" example:"false"`
	EvaluationGeneration int                               `json:"evaluation_generation" example:"2"`
	Offer                *checkoutprojection.OfferSchema   `json:"offer,omitempty"`
	Contract             *confirmContractResponse          `json:"contract,omitempty"`
	PaymentRequired      bool                              `json:"payment_required" example:"true"`
	RedirectURL          string                            `json:"redirect_url,omitempty" example:"https://pay.example/session/abc"`
	ExpiresAt            string                            `json:"expires_at,omitempty" example:"2026-08-09T12:30:00Z"`
	Payment              *checkoutprojection.PaymentSchema `json:"payment,omitempty"`
}

// returnResponse is the customer-facing browser-return projection.
//
// return_url carries only checkout_session_token and the opaque merchant state.
// Neither it nor merchant_state is payment truth; merchants confirm outcomes via
// the status endpoint.
type returnResponse struct {
	CheckoutSessionID uuid.UUID                   `json:"checkout_session_id" format:"uuid"`
	Status            model.CheckoutSessionStatus `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	MerchantState     string                      `json:"merchant_state"`
	ReturnURL         string                      `json:"return_url"`
}

type upsertReturnDestinationRequest struct {
	ReturnURL string `json:"return_url" binding:"required,max=2048"`

	// Enabled is optional. Omit to preserve the stored value (true on create).
	Enabled *bool `json:"enabled,omitempty"`
}

type returnDestinationResponse struct {
	DestinationName string `json:"return_destination_name"`
	ReturnURL       string `json:"return_url"`
	Enabled         bool   `json:"enabled"`
}

// Customer phone REST handling is intentionally jurisdiction-agnostic.
//
// REST only enforces generic input safety (required + max length via binding).
// MerchantProfile.Jurisdiction selects phone validation and canonicalization in
// the checkout session use case. Do not add country prefixes, digit counts, or
// Iran/Turkey-specific regexes here.
func toCreatePartnerInput(c *gin.Context) (checkoutsessionuc.CreatePartnerInput, bool) {
	const op = "checkoutsessionrs.toCreatePartnerInput"

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	var req createPartnerRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	if !req.Currency.IsValid() {
		serdser.SerValidationErr(c, "currency", "validation.currency_invalid")
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	if principal.ExternalOutletID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated outlet is missing", op),
		))
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	// Terminal credential binds the checkout to one outlet. A body outlet that
	// disagrees with the principal is rejected — never taken as authority.
	if req.OutletID != principal.ExternalOutletID {
		serdser.SerErr(c, errAuthenticatedOutletMismatch(op))
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	if err := model.ValidateMerchantTerminalChannel(principal.Channel); err != nil {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated terminal channel is invalid: %w", op, err),
		))
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	if principal.MerchantTerminalID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated terminal id is missing", op),
		))
		return checkoutsessionuc.CreatePartnerInput{}, false
	}

	return checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:   principal.ExternalMerchantID,
			ExternalOutletID:     principal.ExternalOutletID,
			MerchantOrderID:      strings.TrimSpace(req.MerchantOrderID),
			IdempotencyKey:       strings.TrimSpace(req.IdempotencyKey),
			CustomerReference:    strings.TrimSpace(req.CustomerReference),
			ReturnDestination:    req.ReturnDestination,
			MerchantState:        req.MerchantState,
			RequestedAmountMinor: req.RequestedAmountMinor,
			Currency:             req.Currency,
		},
		// Pass raw customer_phone unchanged — no TrimSpace, no country rules.
		CustomerPhone:      req.CustomerPhone,
		PurchaseChannel:    principal.Channel,
		MerchantTerminalID: principal.MerchantTerminalID,
	}, true
}

func authenticatedPartnerPrincipal(c *gin.Context) (merchantterminal.MerchantPrincipal, bool) {
	const op = "checkoutsessionrs.authenticatedPartnerPrincipal"

	principal, ok := merchantterminal.MerchantPrincipalFromContext(c.Request.Context())
	if ok {
		return principal, true
	}

	serdser.SerErr(c, cerr.Unauthorized(
		fmt.Errorf("%s: terminal principal is missing", op),
	))

	return merchantterminal.MerchantPrincipal{}, false
}

func authenticatedMerchantID(c *gin.Context) (model.ExternalMerchantID, bool) {
	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return model.ExternalMerchantID{}, false
	}

	return principal.ExternalMerchantID, true
}

func checkoutSessionIDParam(c *gin.Context) (model.CheckoutSessionID, bool) {
	id, err := model.ParseCheckoutSessionID(c.Param("checkout_session_id"))
	if err != nil || id.IsZero() {
		serdser.SerValidationErr(c, "checkout_session_id", "validation.checkout_session_id_invalid")
		return model.CheckoutSessionID{}, false
	}

	return id, true
}

// checkoutSessionTokenParam parses the merchant/browser-facing public token
// from the checkout_session_token path parameter.
func checkoutSessionTokenParam(c *gin.Context) (model.CheckoutSessionToken, bool) {
	token, err := model.ParseCheckoutSessionToken(c.Param("checkout_session_token"))
	if err != nil || token.IsZero() {
		serdser.SerValidationErr(c, "checkout_session_token", "validation.checkout_session_id_invalid")
		return "", false
	}

	return token, true
}

// checkoutTokenParam parses the customer-facing public token from :checkout_session_token.
func checkoutTokenParam(c *gin.Context) (model.CheckoutSessionToken, bool) {
	token, err := model.ParseCheckoutSessionToken(c.Param("checkout_session_token"))
	if err != nil || token.IsZero() {
		serdser.SerValidationErr(c, "checkout_session_token", "validation.checkout_session_id_invalid")
		return "", false
	}

	return token, true
}

func toPartnerCreateResponse(output checkoutsessionuc.CreatePartnerOutput) partnerCreateResponse {
	return partnerCreateResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		CheckoutURL:          output.CheckoutURL,
		PurchaseChannel:      output.Session.PurchaseChannel,
		EvaluationGeneration: output.Session.EvaluationGeneration,
		ExpiresAt:            output.Session.ExpiresAt,
	}
}

func toSelectCreditKindResponse(output checkoutsessionuc.SelectCreditKindOutput) selectCreditKindResponse {
	resp := selectCreditKindResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		PreferredCreditKind:  output.Session.PreferredCreditKind,
		EvaluationGeneration: output.Session.EvaluationGeneration,
		ExpiresAt:            output.Session.ExpiresAt,
	}

	return resp
}

func toStatusResponse(output checkoutsessionuc.GetPartnerStatusOutput) statusResponse {
	return statusResponse{
		CheckoutSessionToken:   output.CheckoutSessionToken.String(),
		MerchantOrderID:        output.MerchantOrderID,
		Status:                 output.Status,
		AmountMinor:            output.AmountMinor,
		Currency:               output.Currency,
		VerificationDeadlineAt: output.VerificationDeadlineAt,
		CompletedAt:            output.CompletedAt,
		CompletionMethod:       output.CompletionMethod,
		VerifiedAt:             output.VerifiedAt,
	}
}

func toVerifyByMerchantInput(c *gin.Context) (checkoutsessionuc.VerifyByMerchantInput, bool) {
	const op = "checkoutsessionrs.toVerifyByMerchantInput"

	token, ok := checkoutSessionTokenParam(c)
	if !ok {
		return checkoutsessionuc.VerifyByMerchantInput{}, false
	}

	principal, ok := merchantterminal.MerchantPrincipalFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: partner terminal principal is missing", op),
		))
		return checkoutsessionuc.VerifyByMerchantInput{}, false
	}

	if principal.MerchantTerminalID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated terminal id is missing", op),
		))
		return checkoutsessionuc.VerifyByMerchantInput{}, false
	}

	var req verifyByMerchantRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.VerifyByMerchantInput{}, false
	}

	if principal.MerchantOutletID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated outlet is missing", op),
		))
		return checkoutsessionuc.VerifyByMerchantInput{}, false
	}

	return checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: token,
		ExternalMerchantID:   principal.ExternalMerchantID,
		MerchantOutletID:     principal.MerchantOutletID,
		MerchantOrderID:      req.MerchantOrderID,
		TerminalID:           principal.MerchantTerminalID,
	}, true
}

func toVerifyByMerchantResponse(
	output checkoutsessionuc.VerifyByMerchantOutput,
) verifyByMerchantResponse {
	return verifyByMerchantResponse{
		CheckoutSessionToken: output.CheckoutSessionToken.String(),
		MerchantOrderID:      output.MerchantOrderID,
		Status:               output.Status,
		VerifiedAt:           output.VerifiedAt.UTC(),
	}
}

func toConfirmResponse(output checkoutsessionuc.ConfirmOutput) confirmResponse {
	response := confirmResponse{
		CheckoutSessionID:    output.Session.ID.UUID(),
		Status:               output.Session.Status,
		EvaluationGeneration: output.Session.EvaluationGeneration,
	}

	if output.ReconfirmRequired {
		offer := checkoutprojection.Offer(output.Offer)
		response.ReconfirmRequired = true
		response.Offer = &offer

		return response
	}

	response.Contract = &confirmContractResponse{
		ID:     output.Contract.ID.UUID(),
		Status: output.Contract.Status,
	}
	response.PaymentRequired = output.PaymentRequired
	response.Payment = checkoutprojection.CheckoutPayment(output)

	if output.PaymentRequired {
		response.RedirectURL = strings.TrimSpace(output.Payment.PaymentLink)
		response.ExpiresAt = strings.TrimSpace(output.Payment.ExpiresAt)
	}

	return response
}

func toUpsertReturnDestinationInput(c *gin.Context) (checkoutsessionuc.UpsertReturnDestinationInput, bool) {
	const op = "checkoutsessionrs.toUpsertReturnDestinationInput"

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return checkoutsessionuc.UpsertReturnDestinationInput{}, false
	}

	if principal.ExternalOutletID.IsZero() || principal.MerchantOutletID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authenticated outlet is missing", op),
		))
		return checkoutsessionuc.UpsertReturnDestinationInput{}, false
	}

	destinationName, ok := destinationNameParam(c)
	if !ok {
		return checkoutsessionuc.UpsertReturnDestinationInput{}, false
	}

	var req upsertReturnDestinationRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.UpsertReturnDestinationInput{}, false
	}

	return checkoutsessionuc.UpsertReturnDestinationInput{
		ExternalMerchantID: principal.ExternalMerchantID,
		ExternalOutletID:   principal.ExternalOutletID,
		MerchantOutletID:   principal.MerchantOutletID,
		DestinationName:    destinationName,
		// Pass the raw URL unchanged. Leading/trailing whitespace must be rejected
		// by Core policy, not silently normalized at the REST boundary.
		ReturnURL: req.ReturnURL,
		Enabled:   req.Enabled,
	}, true
}

func toReturnDestinationResponse(
	output checkoutsessionuc.UpsertReturnDestinationOutput,
) returnDestinationResponse {
	return returnDestinationResponse{
		DestinationName: output.Destination.DestinationName,
		ReturnURL:       output.Destination.ReturnURL,
		Enabled:         output.Destination.Enabled,
	}
}

func destinationNameParam(c *gin.Context) (string, bool) {
	// Path identity is validated as-is (no trim/lowercase rewriting) using the
	// shared Core grammar so Gin and UseCase reject the same invalid names.
	name := c.Param("return_destination_name")
	if err := returndestination.ValidateDestinationName(name); err != nil {
		serdser.SerValidationErr(c, "return_destination_name", "validation.destination_name_invalid")
		return "", false
	}

	return name, true
}

func toCancelByMerchantInput(c *gin.Context) (checkoutsessionuc.CancelByMerchantInput, bool) {
	token, ok := checkoutSessionTokenParam(c)
	if !ok {
		return checkoutsessionuc.CancelByMerchantInput{}, false
	}

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return checkoutsessionuc.CancelByMerchantInput{}, false
	}

	return checkoutsessionuc.CancelByMerchantInput{
		CheckoutSessionToken: token,
		ExternalMerchantID:   principal.ExternalMerchantID,
		MerchantOutletID:     principal.MerchantOutletID,
	}, true
}

func toCancelByTokenInput(c *gin.Context) (checkoutsessionuc.CancelByTokenInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.CancelByTokenInput{}, false
	}

	return checkoutsessionuc.CancelByTokenInput{Token: token}, true
}

func toConfirmHostedExternalInput(c *gin.Context) (checkoutsessionuc.ConfirmExternalInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.ConfirmExternalInput{}, false
	}

	var req hostedExternalConfirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.ConfirmExternalInput{}, false
	}

	key, valid := header.CheckoutIdempotencyKey(c.Request.Header)
	if !valid {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("checkoutsessionrs.ConfirmHostedExternal: a 1 to 256 byte Idempotency-Key is required")))
		return checkoutsessionuc.ConfirmExternalInput{}, false
	}

	selection, err := req.SepRetry.Selection()
	if err != nil {
		serdser.SerErr(c, err)
		return checkoutsessionuc.ConfirmExternalInput{}, false
	}

	return checkoutsessionuc.ConfirmExternalInput{
		IdempotencyKey:       key,
		SepRetry:             selection,
		Token:                token,
		OTP:                  strings.TrimSpace(req.OTP),
		EvaluationGeneration: req.EvaluationGeneration,
	}, true
}

func toGetHostedConfirmationStatusInput(c *gin.Context) (checkoutsessionuc.GetExternalConfirmationStatusInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.GetExternalConfirmationStatusInput{}, false
	}

	return checkoutsessionuc.GetExternalConfirmationStatusInput{Token: token}, true
}

func toGetHostedExternalInput(c *gin.Context) (checkoutsessionuc.GetExternalInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.GetExternalInput{}, false
	}

	return checkoutsessionuc.GetExternalInput{Token: token}, true
}

func toGetPartnerStatusInput(c *gin.Context) (checkoutsessionuc.GetPartnerStatusInput, bool) {
	token, ok := checkoutSessionTokenParam(c)
	if !ok {
		return checkoutsessionuc.GetPartnerStatusInput{}, false
	}

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return checkoutsessionuc.GetPartnerStatusInput{}, false
	}

	return checkoutsessionuc.GetPartnerStatusInput{
		CheckoutSessionToken: token,
		ExternalMerchantID:   principal.ExternalMerchantID,
		MerchantOutletID:     principal.MerchantOutletID,
	}, true
}

func toRequestHostedExternalOTPInput(c *gin.Context) (checkoutsessionuc.RequestExternalOTPInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.RequestExternalOTPInput{}, false
	}

	var req hostedExternalOTPRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.RequestExternalOTPInput{}, false
	}

	selection, err := req.SepRetry.Selection()
	if err != nil {
		serdser.SerErr(c, err)
		return checkoutsessionuc.RequestExternalOTPInput{}, false
	}

	var key string
	if selection != nil {
		var valid bool
		key, valid = header.CheckoutIdempotencyKey(c.Request.Header)
		if !valid {
			serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("SEP retry OTP requires Idempotency-Key")))
			return checkoutsessionuc.RequestExternalOTPInput{}, false
		}
	}

	return checkoutsessionuc.RequestExternalOTPInput{
		Token:    token,
		SepRetry: selection, IdempotencyKey: key,
		EvaluationGeneration: req.EvaluationGeneration,
	}, true
}

func toReturnHostedExternalInput(c *gin.Context) (checkoutsessionuc.ReturnExternalInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.ReturnExternalInput{}, false
	}

	return checkoutsessionuc.ReturnExternalInput{Token: token}, true
}

func toSelectCreditKindInput(c *gin.Context) (checkoutsessionuc.SelectCreditKindInput, bool) {
	token, ok := checkoutSessionTokenParam(c)
	if !ok {
		return checkoutsessionuc.SelectCreditKindInput{}, false
	}

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return checkoutsessionuc.SelectCreditKindInput{}, false
	}

	var req selectCreditKindRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.SelectCreditKindInput{}, false
	}

	return checkoutsessionuc.SelectCreditKindInput{
		Token:              token,
		ExternalMerchantID: principal.ExternalMerchantID,
		MerchantOutletID:   principal.MerchantOutletID,
		CreditKind:         req.CreditKind,
	}, true
}

func toSelectSelectionInput(c *gin.Context) (checkoutsessionuc.SelectSelectionInput, bool) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return checkoutsessionuc.SelectSelectionInput{}, false
	}

	var req selectSelectionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.SelectSelectionInput{}, false
	}

	return checkoutsessionuc.SelectSelectionInput{
		Token:                        token,
		CreditKind:                   req.CreditKind,
		ExpectedEvaluationGeneration: req.ExpectedEvaluationGeneration,
	}, true
}
