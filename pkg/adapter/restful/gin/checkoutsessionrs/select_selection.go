package checkoutsessionrs

import (
	"net/http"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// SelectSelection handles PUT /api/v1/checkout-sessions/{token}/selection.
//
//	@Summary		Select hosted checkout credit kind
//	@Description	Customer selection that resolves the financing plan, creates the Decision/Offer, and sets SelectedCreditKind. Same-kind PUT is idempotent; a different kind bumps evaluation_generation once.
//	@Tags			Checkout Sessions
//	@Accept			json
//	@Produce		json
//	@Param			token	path		string						true	"Public checkout session token (cs_<64 hex>)"
//	@Param			body	body		selectSelectionRequest		true	"Selected credit kind and expected evaluation generation"
//	@Success		200		{object}	selectSelectionResponse		"Credit kind selected and offer prepared"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		403		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		409		{object}	serdser.ErrorResponse
//	@Failure		500		{object}	serdser.ErrorResponse
//	@Header			200		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{token}/selection [put]
func (rs *resource) SelectSelection(c *gin.Context) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return
	}

	var req selectSelectionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.checkoutSession.SelectSelection(
		c.Request.Context(),
		checkoutsessionuc.SelectSelectionInput{
			Token:                        token,
			CreditKind:                   req.CreditKind,
			ExpectedEvaluationGeneration: req.ExpectedEvaluationGeneration,
		},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutCreditKindSelected,
		serdser.SuccessMessageCheckoutCreditKindSelected,
		toSelectSelectionResponse(output),
	)
}

func toSelectSelectionResponse(output checkoutsessionuc.SelectSelectionOutput) selectSelectionResponse {
	resp := selectSelectionResponse{
		CheckoutSessionID:    output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		SelectedCreditKind:   output.Session.SelectedCreditKind,
		EvaluationGeneration: output.EvaluationGeneration,
		ExpiresAt:            output.Session.ExpiresAt,
	}

	if output.Offer.Outcome != "" {
		safe := checkoutprojection.HostedOffer(output.Offer)
		resp.Offer = &safe
	}

	return resp
}
