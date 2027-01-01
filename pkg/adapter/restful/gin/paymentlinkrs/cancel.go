package paymentlinkrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

// Cancel cancels the exact authenticated Payment Link checkout version.
//
//	@Summary		Cancel an owned Payment Link checkout
//	@Description	Idempotently cancel when no financial commitment remains unresolved. A finalized sale or uncertain payment cannot be canceled using this route. A retired or revoked link does not prevent cancellation of its original checkout.
//	@Tags		Payment Links
//	@Produce	json
//	@Param		payment_link_token	path	string	true	"Original public payment-link token"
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
//	@Router		/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/cancel [post]
func (rs *resource) Cancel(c *gin.Context) {
	const op = "paymentlinkrs.resource.Cancel"
	pointInput, ok := toPointBuyerSession(c, op)
	if !ok {
		return
	}

	// Do not call Get/prepare before cancellation: availability, offer projection
	// or an external credit check may fail after the original commitment.
	if rs.pointCheckout != nil {
		output, err := rs.pointCheckout.Cancel(c.Request.Context(), pointInput)
		if err == nil {
			serCancel(c, output)
			return
		}
		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			serdser.SerErr(c, err)
			return
		}
	}

	link, customer, token, ok := rs.resolveOwnedSessionParams(c, "paymentlinkrs.toGetCheckoutSessionInput")
	if !ok {
		return
	}
	input := toGetCheckoutSessionInput(link, customer, token)
	output, err := rs.checkoutSession.CancelPaymentLinkSession(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serCancel(c, output)
}
