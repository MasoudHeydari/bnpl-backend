package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Confirm handles POST .../checkout-sessions/{checkout_session_token}/confirm.
//
//	@Summary		Confirm payment-link checkout
//	@Description	JWT customer confirms the selected evaluation generation without OTP. A Point confirmation is bound to the exact previously selected plan version and frozen terms. Point checkout requests also require a stable Idempotency-Key. Reconfirmation returns the updated Offer and no payment continuation.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			payment_link_token					path		string					true	"Public payment-link token"
//	@Param			checkout_session_token			path		string					true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string					true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string					true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string					true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string					true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			X-Trace-Id				header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			Idempotency-Key		header	string	true	"Stable buyer command key; network replay keeps the same key; new explicit retry uses a new key"
//	@Param			body					body		confirmRequest			true	"Confirm payload"
//	@Success		200						{object}	ConfirmSuccessSchema	"Checkout confirmed"
//	@Failure		400						{object}	serdser.ErrorResponse
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		422						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/confirm [post]
func (rs *resource) Confirm(c *gin.Context) {
	if rs.tryConfirmPointCheckout(c) {
		return
	}

	auth, ok := checkoutAuth(c, "paymentlinkrs.toConfirmInput")
	if !ok {
		return
	}

	link, customer, token, ok := rs.resolveOwnedSessionParams(c, "paymentlinkrs.toConfirmInput")
	if !ok {
		return
	}

	input, ok := toConfirmInput(
		c,
		auth,
		link,
		customer,
		token,
	)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.ConfirmPaymentLink(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutConfirmed,
		serdser.SuccessMessagePaymentLinkCheckoutConfirmed,
		toConfirmResponse(c.Request.Context(), output),
	)
}

func (rs *resource) tryConfirmPointCheckout(c *gin.Context) bool {
	input, _, handled := rs.findPointSession(c, true)
	if !handled || input.Token == "" {
		return handled
	}

	generation, command, ok := pointConfirmRequest(c, &input)
	if !ok {
		return true
	}

	output, err := rs.pointCheckout.Confirm(c.Request.Context(), input, generation, command)
	if err != nil {
		serdser.SerErr(c, err)

		return true
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutConfirmed,
		serdser.SuccessMessagePaymentLinkCheckoutConfirmed,
		toConfirmResponse(c.Request.Context(), output),
	)

	return true
}
