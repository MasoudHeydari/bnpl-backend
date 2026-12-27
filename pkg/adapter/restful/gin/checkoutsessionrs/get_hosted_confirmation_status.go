package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// GetHostedConfirmationStatus handles GET /api/v1/checkout-sessions/{token}/confirmation-status.
//
//	@Summary		Poll hosted checkout confirmation status
//	@Description	Unauthenticated token API. Read-only projection of durable confirmation state after an inconclusive Confirm. Never starts a Saga, creates a Contract/PaymentAttempt, calls Financial Core, or mutates state. Does not expose payment URLs, Contract IDs, Saga IDs, or Financial Core identifiers.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			token	path		string									true	"Public checkout session token (cs_<64 hex>)"
//	@Success		200		{object}	HostedConfirmationStatusSuccessSchema	"Success"
//	@Failure		400		{object}	serdser.ErrorResponse
//	@Failure		404		{object}	serdser.ErrorResponse
//	@Failure		500		{object}	serdser.ErrorResponse
//	@Header			200		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500		{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/checkout-sessions/{token}/confirmation-status [get]
func (rs *resource) GetHostedConfirmationStatus(c *gin.Context) {
	token, ok := checkoutTokenParam(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.GetExternalConfirmationStatus(
		c.Request.Context(),
		checkoutsessionuc.GetExternalConfirmationStatusInput{Token: token},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeCheckoutConfirmationStatusRetrieved,
		serdser.SuccessMessageCheckoutConfirmationStatusRetrieved,
		toHostedConfirmationStatusResponse(output),
	)
}
