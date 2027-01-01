package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ConfirmHostedExternal handles POST /api/v1/checkout-sessions/{checkout_session_token}/confirm.
//
//	@Summary		Confirm hosted external checkout
//	@Description	Unauthenticated. Verifies the SMS code, then runs Confirm & Pay for the customer bound to the checkout. A stale evaluation_generation returns reconfirm_required with the refreshed offer.
//	@Tags			Checkout Sessions
//	@Accept			json
//	@Produce		json
//	@Param			checkout_session_token	path		string								true	"Public checkout session token (cs_<64 hex>)"
//	@Param			Idempotency-Key	header	string	true	"Stable buyer command key; reuse after a network error; new explicit retry uses a new key"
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
//	@Router			/api/v1/checkout-sessions/{checkout_session_token}/confirm [post]
func (rs *resource) ConfirmHostedExternal(c *gin.Context) {
	input, ok := toConfirmHostedExternalInput(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.ConfirmExternal(
		c.Request.Context(),
		input,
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
