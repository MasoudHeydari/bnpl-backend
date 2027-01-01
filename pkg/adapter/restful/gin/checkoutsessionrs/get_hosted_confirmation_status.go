package checkoutsessionrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// GetHostedConfirmationStatus handles GET /api/v1/checkout-sessions/{checkout_session_token}/confirmation-status.
//
//	@Summary		Poll hosted checkout confirmation status
//	@Description	Unauthenticated token API. Read-only projection of durable confirmation state after an inconclusive Confirm. Never starts a Saga, creates a Contract/PaymentAttempt, calls Financial Core, or mutates state. Does not expose payment URLs, Contract IDs, Saga IDs, or Financial Core identifiers.
//	@Tags			Checkout Sessions
//	@Produce		json
//	@Param			checkout_session_token	path		string									true	"Public checkout session token (cs_<64 hex>)"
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
//	@Router			/api/v1/checkout-sessions/{checkout_session_token}/confirmation-status [get]
func (rs *resource) GetHostedConfirmationStatus(c *gin.Context) {
	input, ok := toGetHostedConfirmationStatusInput(c)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.GetExternalConfirmationStatus(
		c.Request.Context(),
		input,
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
		toHostedConfirmationStatusResponse(c.Request.Context(), output),
	)
}
