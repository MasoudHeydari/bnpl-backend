package checkoutsessionrs

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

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
