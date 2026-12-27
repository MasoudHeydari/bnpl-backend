package merchantpaymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// History handles GET /api/v1/merchant/payment/links/{id}/history.
//
//	@Summary		List merchant payment link history
//	@Description	Returns version history for the payment-link root chain. Empty list is 200 when history is empty.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant. Never returns public_token plaintext.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	HistorySuccessSchema	"Payment link history listed"
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment/links/{id}/history [get]
func (rs *resource) History(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.History(c.Request.Context(), merchantpaymentlinkuc.HistoryInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	items := make([]linkResponse, 0, len(output.Items))
	for _, item := range output.Items {
		items = append(items, toLinkResponse(item))
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPaymentLinkHistoryListed,
		serdser.SuccessMessageMerchantPaymentLinkHistoryListed,
		items,
	)
}
