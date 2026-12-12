package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// GetPartnerStatus handles GET /api/v1/partner/checkout-sessions/{checkout_session_id}.
//
//	@Summary		Get partner checkout status
//	@Description	Authoritative BNPL outcome inquiry for a checkout owned by the authenticated merchant.
//	@Description	Returns checkout_session_id, merchant_order_id, status, amount_minor, currency, verification_deadline_at when verify_pending, and completed_at/completion_method when completed (verified_at only for merchant_verified).
//	@Description	Read-only: never mutates checkout state, never verifies, and never enqueues lifecycle events. Browser return parameters are never payment confirmation.
//	@Description	Does not expose customer credit, installment offers, provider selection, or Financial Core payment identifiers.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			X-Terminal-Id		header		string				true	"Public numeric terminal identifier of the partner"
//	@Param			X-API-Key			header		string				true	"Secret API key of the partner terminal"
//	@Param			X-Trace-Id			header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			checkout_session_id	path		string				true	"Public checkout session token (cs_<64 hex>)"
//	@Success		200					{object}	StatusSuccessSchema	"Success"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		TerminalID && TerminalAPIKey
//	@Router			/api/v1/partner/checkout-sessions/{checkout_session_id} [get]
func (rs *resource) GetPartnerStatus(c *gin.Context) {
	token, ok := checkoutSessionTokenParam(c)
	if !ok {
		return
	}

	principal, ok := authenticatedPartnerPrincipal(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.GetPartnerStatus(
		c.Request.Context(),
		checkoutsessionuc.GetPartnerStatusInput{
			CheckoutSessionToken: token,
			ExternalMerchantID:   principal.ExternalMerchantID,
			MerchantOutletID:     principal.MerchantOutletID,
		},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutSessionRetrieved,
		serdser.SuccessMessageCheckoutSessionRetrieved,
		toStatusResponse(output),
	)
}
