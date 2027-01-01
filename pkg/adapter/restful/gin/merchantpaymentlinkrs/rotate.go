package merchantpaymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Rotate handles POST /api/v1/merchant/payment-links/{payment_link_id}/rotate.
//
//	@Summary		Rotate merchant payment link token
//	@Description	Issues a new payment_link_token version of the authorized Outlet or published Point link; previous active version becomes retiring for the grace window. Point requires ALL_OUTLETS scope and inherits the exact activation revision of the existing chain. Current publication prerequisites are rechecked; no plan is supplied or bound.
//	@Description	Show-once payment_link_token. Idempotent per logical link and Idempotency-Key; grace mismatch on same key is 409.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant.
//	@Tags			Merchant Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			payment_link_id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token; retries with the same key return the same payment_link_token"
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		RotateRequestSchema		false	"Optional grace_period_seconds (default from config)"
//	@Success		201					{object}	RotateSuccessSchema		"Payment link rotated"
//	@Success		200					{object}	RotateSuccessSchema		"Idempotent replay"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Header			422					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header 503 {string} X-Trace-Id "Always set: reuse inbound value or generate"
//	@Header 503 {string} X-Request-Id "Always set: reuse inbound value or generate"
//	@Header 503 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment-links/{payment_link_id}/rotate [post]
func (rs *resource) Rotate(c *gin.Context) {
	input, ok := toRotateInput(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.Rotate(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	c.Header("Cache-Control", cacheControlNoStore)

	status := http.StatusCreated
	if output.Replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantPaymentLinkRotated,
		serdser.SuccessMessageMerchantPaymentLinkRotated,
		toRotateResponse(output),
	)
}
