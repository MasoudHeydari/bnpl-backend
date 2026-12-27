package merchantpaymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Rotate handles POST /api/v1/merchant/payment/links/{id}/rotate.
//
//	@Summary		Rotate merchant payment link token
//	@Description	Issues a new public_token version; previous active version becomes retiring for the grace window.
//	@Description	Show-once public_token. Idempotent per logical link and Idempotency-Key; grace mismatch on same key is 409.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant.
//	@Tags			Merchant Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token; retries with the same key return the same public_token"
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
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment/links/{id}/rotate [post]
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

	var retiring *retiringLinkResponse
	if output.Retiring != nil {
		retiring = &retiringLinkResponse{
			LinkID:     output.Retiring.LinkID,
			Version:    output.Retiring.Version,
			ValidUntil: output.Retiring.ValidUntil,
		}
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantPaymentLinkRotated,
		serdser.SuccessMessageMerchantPaymentLinkRotated,
		rotateResponse{
			PreviewOnly:        output.PreviewOnly,
			PointID:            output.PointID,
			ActivationRevision: output.ActivationRevision,
			LinkID:             output.LinkID,
			RootLinkID:         output.RootLinkID,
			ExternalMerchantID: output.ExternalMerchantID,
			Version:            output.Version,
			Status:             output.Status,
			PublicToken:        output.PublicToken,
			ValidFrom:          output.ValidFrom,
			Retiring:           retiring,
			ExpiresAt:          output.ExpiresAt,
			Replayed:           output.Replayed,
		},
	)
}
