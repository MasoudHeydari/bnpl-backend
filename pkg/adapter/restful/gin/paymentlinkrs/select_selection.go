package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// SelectSelection handles PUT .../checkout/sessions/{session_token}/selection.
//
//	@Summary		Select payment-link credit kind
//	@Description	JWT customer selects an exact eligible plan_version_id for a Point link, or a credit_kind for an Outlet link, and receives an approved Offer or safe denial. Point choices consume the expected evaluation generation; identical replay returns the same decision. No OTP.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			token					path		string						true	"Public payment-link token"
//	@Param			session_token			path		string						true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string						true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string						true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string						true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string						true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			X-Trace-Id				header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body					body		selectSelectionRequest		true	"Credit-kind selection"
//	@Success		200						{object}	SelectSelectionSuccessSchema	"Selection updated"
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
//	@Router			/api/v1/payment/links/{token}/checkout/sessions/{session_token}/selection [put]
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
