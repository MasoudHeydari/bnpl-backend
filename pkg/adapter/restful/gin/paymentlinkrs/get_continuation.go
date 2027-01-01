package paymentlinkrs

import (
	"github.com/gin-gonic/gin"
)

// GetContinuation reads the owned checkout without using the old public link.
//
//	@Summary		Read authenticated Payment Link checkout
//	@Description	Load the original checkout after return or refresh, even after the source link is retired. The gateway supplies normal customer authentication.
//	@Tags		Payment Links
//	@Produce		json
//	@Param		checkout_session_token	path	string	true	"Checkout session public token (cs_...)"
//	@Param		x-auth-subject-id	header	string	true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param		x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param		x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param		x-auth-permissions	header	string	true	"Gateway permissions"	example(bnpl:checkoutsessions:read:self)
//	@Success		200	{object}	GetCheckoutSessionSuccessSchema
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router		/api/v1/payment-links/checkout-sessions/{checkout_session_token} [get]
func (rs *resource) GetContinuation(c *gin.Context) {
	rs.GetCheckoutSession(c)
}
