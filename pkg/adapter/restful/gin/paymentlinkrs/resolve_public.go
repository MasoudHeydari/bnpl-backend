package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ResolvePublic handles GET /api/v1/payment-links/{payment_link_token}.
//
//	@Summary		Resolve public payment link
//	@Description	Returns merchant/presence display info for a usable payment link token.
//	@Description	No customer credit facts. Only published links resolve; preview_only is false. Publication does not guarantee purchase eligibility or financial readiness. Active and retiring-within-grace tokens resolve; revoked/expired return 404.
//	@Tags			Payment Links
//	@Produce		json
//	@Param			payment_link_token				path		string						true	"Public payment-link token"
//	@Param			X-Trace-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	ResolvePublicSuccessSchema	"Payment link resolved"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		429					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			429					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			429					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			429					{integer}	Retry-After		"Seconds until another attempt"
//	@Header			429					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/payment-links/{payment_link_token} [get]
func (rs *resource) ResolvePublic(c *gin.Context) {
	token, clientIP, proxyProof, ok := resolvePublicParams(c)
	if !ok {
		return
	}

	input := toResolvePublicInput(token, rs.paymentLink.TrustedClientKey(clientIP, proxyProof))
	resolve := rs.resolvePointAware
	if resolve == nil {
		resolve = rs.paymentLink.ResolvePublic
	}

	output, err := resolve(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkResolved,
		serdser.SuccessMessagePaymentLinkResolved,
		toResolvePublicResponse(output),
	)
}
