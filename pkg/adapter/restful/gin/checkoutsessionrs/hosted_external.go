package checkoutsessionrs

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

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
	CheckoutSessionID    string                                        `json:"checkout_session_id" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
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
	EvaluationGeneration int `json:"evaluation_generation" binding:"required,min=1" example:"1"`

	// OTP is the six-digit code delivered by SMS. Format is enforced by the use case.
	OTP               string `json:"otp" binding:"required" example:"123456"`
	RetryPaymentToken string `json:"retry_payment_token,omitempty" binding:"omitempty,uuid"`
}

// hostedExternalConfirmResponse mirrors confirmResponse but addresses the
// checkout by its public token instead of the internal UUID. Offer uses the
// credit-safe hosted projection (no available_credit_minor).
type hostedExternalConfirmResponse struct {
	CheckoutSessionID    string                                `json:"checkout_session_id" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus           `json:"status" enums:"open,confirming,processing,completed,canceled,expired,unavailable"`
	ReconfirmRequired    bool                                  `json:"reconfirm_required" example:"false"`
	EvaluationGeneration int                                   `json:"evaluation_generation" example:"2"`
	Offer                *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
	Contract             *confirmContractResponse              `json:"contract,omitempty"`
	PaymentRequired      bool                                  `json:"payment_required" example:"true"`
	RedirectURL          string                                `json:"redirect_url,omitempty" example:"https://pay.example/session/abc"`
	ExpiresAt            string                                `json:"expires_at,omitempty" example:"2026-08-09T12:30:00Z"`
}

func toHostedExternalGetResponse(output checkoutsessionuc.GetExternalOutput) hostedExternalGetResponse {
	resp := hostedExternalGetResponse{
		CheckoutSessionID:    output.Token.String(),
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
		CheckoutSessionID:    output.Session.PublicToken.String(),
		Status:               base.Status,
		ReconfirmRequired:    base.ReconfirmRequired,
		EvaluationGeneration: base.EvaluationGeneration,
		Offer:                offer,
		Contract:             base.Contract,
		PaymentRequired:      base.PaymentRequired,
		RedirectURL:          base.RedirectURL,
		ExpiresAt:            base.ExpiresAt,
	}
}

// GetHostedExternal handles GET /api/v1/checkout-sessions/{token}.
//
//	@Summary		Get hosted external checkout
//	@Description	Unauthenticated read-only hosted page projection. Returns merchant display name, amount, evaluation_generation, the prepared privacy-safe offer (when available), and the masked verification destination. Never creates a Decision, binds a customer, sends OTP, or calls Financial Core.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			token	path		string							true	"Public checkout session token (cs_<64 hex>)"
//	@Success		200		{object}	HostedExternalGetSuccessSchema	"Success"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		500		{object}	serdser.ErrorResponse
//	@Header			200		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{token} [get]
func (rs *resource) GetHostedExternal(c *gin.Context) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.GetExternal(
		c.Request.Context(),
		checkoutsessionuc.GetExternalInput{Token: token},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutSessionRetrieved,
		serdser.SuccessMessageCheckoutSessionRetrieved,
		toHostedExternalGetResponse(output),
	)
}

// ConfirmHostedExternal handles POST /api/v1/checkout-sessions/{token}/confirm.
//
//	@Summary		Confirm hosted external checkout
//	@Description	Unauthenticated. Verifies the SMS code, then runs Confirm & Pay for the customer bound to the checkout. A stale evaluation_generation returns reconfirm_required with the refreshed offer.
//	@Tags			Checkout Sessions
//	@Accept			json
//	@Produce		json
//	@Param			token	path		string								true	"Public checkout session token (cs_<64 hex>)"
//	@Param			Idempotency-Key	header	string	true	"Stable buyer command key; reuse after a network error; new retry includes retry_payment_token"
//	@Param			body	body		HostedExternalConfirmRequestSchema	true	"Offer version and SMS verification code"
//	@Success		200		{object}	HostedExternalConfirmSuccessSchema	"Success"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		403		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		409		{object}	serdser.ErrorResponse
//	@Failure		422		{object}	serdser.ErrorResponse
//	@Failure		500		{object}	serdser.ErrorResponse
//	@Header			200		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{token}/confirm [post]
func (rs *resource) ConfirmHostedExternal(c *gin.Context) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return
	}

	var req hostedExternalConfirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	key := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if key == "" || len(key) > 256 {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("checkoutsessionrs.ConfirmHostedExternal: a 1 to 256 byte Idempotency-Key is required")))
		return
	}

	output, err := rs.checkoutSession.ConfirmExternal(
		c.Request.Context(),
		checkoutsessionuc.ConfirmExternalInput{
			IdempotencyKey: key, RetryPaymentToken: req.RetryPaymentToken,
			Token:                token,
			OTP:                  strings.TrimSpace(req.OTP),
			EvaluationGeneration: req.EvaluationGeneration,
		},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	if output.ReconfirmRequired {
		serdser.Ser(
			c,
			http.StatusOK,
			serdser.SuccessCodeCheckoutSessionReconfirmRequired,
			serdser.SuccessMessageCheckoutSessionReconfirmRequired,
			toHostedExternalConfirmResponse(output),
		)

		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutSessionConfirmed,
		serdser.SuccessMessageCheckoutSessionConfirmed,
		toHostedExternalConfirmResponse(output),
	)
}

// ReturnHostedExternal handles GET /api/v1/checkout-sessions/{token}/return.
//
//	@Summary		Return from hosted external checkout
//	@Description	Unauthenticated browser navigation only. Redirects to the merchant ReturnURL persisted at checkout creation. Never accepts a destination URL from the request. Browser arrival is NOT payment or order-fulfillment authority — merchants must trust Partner Inquiry status=completed.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			token	path		string	true	"Public checkout session token (cs_<64 hex>)"
//	@Success		302		{string}	string	"Redirect to the pre-registered merchant return URL"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		500		{object}	serdser.ErrorResponse
//	@Header			302		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			302		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			302		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{token}/return [get]
func (rs *resource) ReturnHostedExternal(c *gin.Context) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.ReturnExternal(
		c.Request.Context(),
		checkoutsessionuc.ReturnExternalInput{Token: token},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	// Query parameters such as ?url= are intentionally ignored: destination
	// authority is only the persisted merchant ReturnURL.
	c.Redirect(http.StatusFound, output.RedirectURL)
}
