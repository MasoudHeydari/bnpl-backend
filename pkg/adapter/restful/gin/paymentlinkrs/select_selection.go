package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// SelectSelection handles PUT .../checkout-sessions/{checkout_session_token}/selection.
//
//	@Summary		Select payment-link financing
//	@Description	Authenticated Point: send only plan_version_id (exact current eligible UUID); Outlet: send only credit_kind (pay_in_installments or pay_next_month). Both require expected_evaluation_generation from the latest session response. A success returns an Offer or safe denial; Point selection consumes the generation and exact replay returns the same Decision. A stale generation or unavailable plan conflicts (409); ambiguous or incomplete selection fails validation (422). Unknown fields or malformed JSON fail (400). No OTP.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			payment_link_token					path		string						true	"Public payment-link token"
//	@Param			checkout_session_token			path		string						true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string						true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string						true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string						true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string						true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			X-Trace-Id				header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body					body		selectSelectionRequest		true	"Point: plan_version_id only; Outlet: credit_kind only; expected_evaluation_generation required"
//	@Success		200						{object}	SelectSelectionSuccessSchema	"Selection updated"
//	@Failure		400						{object}	serdser.ErrorResponse
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		409						{object}	serdser.ErrorResponse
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
//	@Header			409						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/selection [put]
func (rs *resource) SelectSelection(c *gin.Context) {
	if rs.trySelectPointCheckout(c) {
		return
	}

	link, customer, token, ok := rs.resolveOwnedSessionParams(c, "paymentlinkrs.toSelectSelectionInput")
	if !ok {
		return
	}

	input, ok := toSelectSelectionInput(c, link, customer, token)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.SelectPaymentLinkSelection(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSelectionUpdated,
		serdser.SuccessMessagePaymentLinkCheckoutSelectionUpdated,
		toSelectSelectionResponse(c.Request.Context(), output),
	)
}

func (rs *resource) trySelectPointCheckout(c *gin.Context) bool {
	input, _, handled := rs.findPointSession(c, true)
	if !handled || input.Token == "" {
		return handled
	}

	req, ok := pointSelectionRequest(c)
	if !ok {
		return true
	}

	output, err := rs.pointCheckout.Select(c.Request.Context(), input, req.PlanVersionID, req.ExpectedEvaluationGeneration)
	if err != nil {
		serdser.SerErr(c, err)

		return true
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSelectionUpdated,
		serdser.SuccessMessagePaymentLinkCheckoutSelectionUpdated,
		toSelectSelectionResponse(c.Request.Context(), output),
	)

	return true
}
