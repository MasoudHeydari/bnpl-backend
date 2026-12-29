package merchantpaymentlinkrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"net/http"
)

// Create handles POST /api/v1/merchant/payment/links.
//
//	@Summary		Create merchant payment link
//	@Description	Creates a payment link for either an authorized Outlet, or an exact active Acceptance Point when outlet-free checkout is available.
//	@Description	Merchant and ownership come from the trusted workspace, not the actor subject or request body. For a Point all four fields point_id, expected_activation_revision, plan_id, and plan_version_id are required; omit external_outlet_id. Point requires ALL_OUTLETS scope and the exact approved plan/version pair. For an Outlet supply external_outlet_id only and omit all four Point fields. A published Point link is not a preview; financial confirmation separately checks current eligibility and readiness.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant. No terminal/API key; public_token is show-once.
//	@Description	Idempotent per merchant and Idempotency-Key within the replay window; authorization and readiness are rechecked. Published Point links use the same List, Get, Rotate, Revoke and History routes with ALL_OUTLETS scope. Rotation inherits the exact published Point activation revision and plan pair and revalidates readiness.
//	@Tags			Merchant Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string					true	"Authenticated Identity Service actor UUID; merchant ownership comes from the trusted workspace"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token; retries with the same key return the same public_token"
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		CreateRequestSchema		true	"Exactly one binding: external_outlet_id, or all four required Point fields point_id, expected_activation_revision, plan_id and plan_version_id"
//	@Success		201					{object}	CreateSuccessSchema		"Payment link created"
//	@Success		200					{object}	CreateSuccessSchema		"Idempotent replay"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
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
//	@Header			503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/merchant/payment/links [post]
func (rs *resource) Create(c *gin.Context) {
	input, ok := toCreateInput(c)
	if !ok {
		return
	}

	if input.point != nil {
		rs.createPoint(c, *input.point)
		return
	}

	output, err := rs.paymentLink.Create(c.Request.Context(), input.outlet)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	sendCreatedLink(c, toCreateResponse(output))
}

func (rs *resource) createPoint(c *gin.Context, input merchantpaymentlinkuc.IssuePointLinkInput) {
	const op = "merchantpaymentlinkrs.resource.createPoint"

	if rs.issuePointLink == nil {
		serdser.SerErr(c, errPointPublicationNotConfigured(op))
		return
	}

	output, err := rs.issuePointLink(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	sendCreatedLink(c, toPointCreateResponse(output))
}

func sendCreatedLink(c *gin.Context, response createResponse) {
	c.Header("Cache-Control", cacheControlNoStore)
	status := http.StatusCreated
	if response.Replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantPaymentLinkCreated,
		serdser.SuccessMessageMerchantPaymentLinkCreated,
		response,
	)
}
