package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// RequestHostedExternalOTP handles POST /api/v1/checkout-sessions/{checkout_session_token}/otp-challenges.
//
//	@Summary		Request hosted checkout OTP
//	@Description	Unauthenticated token API. Issues or idempotently returns the current SMS OTP for initial verification or payment continuation. Never prepares offers, never creates financial operations, and never calls Financial Core. Does not send SMS while an unused OTP is valid or while the original issuance window is still active.
//	@Tags			Checkout Sessions
//	@Accept			json
//	@Produce		json
//	@Param			checkout_session_token	path		string							true	"Public checkout session token (cs_<64 hex>)"
//	@Param			body	body		HostedExternalOTPRequestSchema	true	"Offer generation the OTP must authorize"
//	@Success		200		{object}	HostedExternalOTPSuccessSchema	"Success"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		409		{object}	serdser.ErrorResponse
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
//	@Header			409		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{checkout_session_token}/otp-challenges [post]
func (rs *resource) RequestHostedExternalOTP(c *gin.Context) {
	input, ok := toRequestHostedExternalOTPInput(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.RequestExternalOTP(
		c.Request.Context(),
		input,
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutOTPRequested,
		serdser.SuccessMessageCheckoutOTPRequested,
		toHostedExternalOTPResponse(output),
	)
}
