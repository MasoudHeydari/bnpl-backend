package paymentlinkrs

import (
	"github.com/gin-gonic/gin"
)

// ConfirmContinuation accepts terms or recovers an already-owned checkout.
//
//	@Summary		Confirm or recover an existing Payment Link checkout
//	@Description	New commitments recheck the exact source link; authorized previous operations retain recovery. Point checkout requests also require a stable Idempotency-Key.
//	@Tags		Payment Links
//	@Accept		json
//	@Produce		json
//	@Param		session_token	path	string		true	"Checkout session public token (cs_...)"
//	@Param		body		body	confirmRequest	true	"Current offer generation"
//	@Param		Idempotency-Key	header	string	true	"Stable buyer command key; network replay keeps the same key; new explicit retry uses a new key and retry_payment_token"
//	@Param		x-auth-subject-id	header	string	true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param		x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param		x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param		x-auth-permissions	header	string	true	"Gateway permissions"	example(bnpl:checkoutsessions:start:self)
//	@Success		200	{object}	ConfirmSuccessSchema
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router		/api/v1/payment/links/checkout/sessions/{session_token}/confirm [post]
func (rs *resource) ConfirmContinuation(c *gin.Context) {
	rs.Confirm(c)
}
