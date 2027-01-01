package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ReturnHostedExternal handles GET /api/v1/checkout-sessions/{checkout_session_token}/return.
//
//	@Summary		Return from hosted external checkout
//	@Description	Unauthenticated browser navigation only. Redirects to the merchant ReturnURL persisted at checkout creation. Never accepts a destination URL from the request. Browser arrival is NOT payment or order-fulfillment authority — merchants must trust Partner Inquiry status=completed.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			checkout_session_token	path		string	true	"Public checkout session token (cs_<64 hex>)"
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
//	@Router			/api/v1/checkout-sessions/{checkout_session_token}/return [get]
func (rs *resource) ReturnHostedExternal(c *gin.Context) {
	input, ok := toReturnHostedExternalInput(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.ReturnExternal(
		c.Request.Context(),
		input,
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	// Query parameters such as ?url= are intentionally ignored: destination
	// authority is only the persisted merchant ReturnURL.
	c.Redirect(http.StatusFound, output.RedirectURL)
}
