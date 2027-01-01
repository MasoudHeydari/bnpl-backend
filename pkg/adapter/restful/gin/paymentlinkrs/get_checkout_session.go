package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// GetCheckoutSession handles GET .../checkout-sessions/{checkout_session_token}.
//
//	@Summary		Get payment-link checkout session
//	@Description	JWT customer loads their checkout, exact available Point plan versions and any frozen Offer terms. A completed automatic Point purchase includes the matching receipt. No OTP.
//	@Tags			Payment Links
//	@Produce		json
//	@Param			payment_link_token					path		string							true	"Public payment-link token"
//	@Param			checkout_session_token			path		string							true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string							true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string							true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string							true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string							true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:read:self)
//	@Param			X-Trace-Id				header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200						{object}	GetCheckoutSessionSuccessSchema	"Checkout session retrieved"
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token} [get]
func (rs *resource) GetCheckoutSession(c *gin.Context) {
	if rs.tryGetPointCheckout(c) {
		return
	}

	link, customer, token, ok := rs.resolveOwnedSessionParams(c, "paymentlinkrs.toGetCheckoutSessionInput")
	if !ok {
		return
	}

	input := toGetCheckoutSessionInput(link, customer, token)
	output, err := rs.checkoutSession.GetPaymentLinkSession(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSessionRetrieved,
		serdser.SuccessMessagePaymentLinkCheckoutSessionRetrieved,
		toGetCheckoutSessionResponse(c.Request.Context(), output),
	)
}

func (rs *resource) tryGetPointCheckout(c *gin.Context) bool {
	in, output, handled := rs.findPointSession(c, false)
	if handled && in.Token != "" {
		serdser.Ser(
			c,
			http.StatusOK,
			serdser.SuccessCodePaymentLinkCheckoutSessionRetrieved,
			serdser.SuccessMessagePaymentLinkCheckoutSessionRetrieved,
			toGetCheckoutSessionResponse(c.Request.Context(), output),
		)
	}

	return handled
}
