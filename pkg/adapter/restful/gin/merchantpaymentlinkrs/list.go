package merchantpaymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// List handles GET /api/v1/merchant/payment-links.
//
//	@Summary		List merchant payment links
//	@Description	Returns current payment-link versions for authorized Outlets and published Point links for the same merchant with ALL_OUTLETS scope. Point drafts and unpublished preview links are excluded. Optional acceptance_point_id filters only the exact Point with ALL_OUTLETS scope. Empty results return 200.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant. Never returns payment_link_token plaintext.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			x-auth-subject-id	header		string				true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string				true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string				true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string				true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param acceptance_point_id query string false "Exact published Acceptance Point UUID; requires ALL_OUTLETS scope" format(uuid)
//	@Success		200					{object}	ListSuccessSchema	"Payment links listed"
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header 400 {string} X-Trace-Id "Always set: reuse inbound value or generate"
//	@Header 400 {string} X-Request-Id "Always set: reuse inbound value or generate"
//	@Header 400 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment-links [get]
func (rs *resource) List(c *gin.Context) {
	input, ok := toListInput(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.List(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPaymentLinksListed,
		serdser.SuccessMessageMerchantPaymentLinksListed,
		toLinkResponses(output.Items),
	)
}
