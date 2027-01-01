package paymentlinkrs

import (
	"github.com/gin-gonic/gin"
)

// CancelContinuation cancels an owned checkout without requiring its old link token.
//
//	@Summary		Cancel an existing authenticated Payment Link checkout
//	@Description	Same cancellation and financial-safety rules as the original nested route, including after link retirement. A retry of a prior successful cancellation returns the stored terminal status.
//	@Tags		Payment Links
//	@Produce	json
//	@Param		checkout_session_token	path	string	true	"Checkout session public token (cs_...)"
//	@Param		x-auth-subject-id	header	string	true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param		x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param		x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param		x-auth-permissions	header	string	true	"Gateway permissions"	example(bnpl:checkoutsessions:start:self)
//	@Success	200	{object}	checkoutprojection.CancelSuccessSchema
//	@Failure	400	{object}	serdser.ErrorResponse
//	@Failure	401	{object}	serdser.ErrorResponse
//	@Failure	403	{object}	serdser.ErrorResponse
//	@Failure	404	{object}	serdser.ErrorResponse
//	@Failure	409	{object}	serdser.ErrorResponse
//	@Failure	422	{object}	serdser.ErrorResponse
//	@Failure	500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security	PermissionAuth
//	@Router		/api/v1/payment-links/checkout-sessions/{checkout_session_token}/cancel [post]
func (rs *resource) CancelContinuation(c *gin.Context) { rs.Cancel(c) }
