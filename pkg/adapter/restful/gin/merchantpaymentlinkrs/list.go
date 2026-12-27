package merchantpaymentlinkrs

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// List handles GET /api/v1/merchant/payment/links.
//
//	@Summary		List merchant payment links
//	@Description	Returns current payment-link versions for authorized outlets only. Empty scope or empty list returns 200 with no items.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant. Never returns public_token plaintext.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			x-auth-subject-id	header		string				true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string				true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string				true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string				true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	ListSuccessSchema	"Payment links listed"
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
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
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment/links [get]
func (rs *resource) List(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	var pointID *model.MerchantAcceptancePointID
	if raw := strings.TrimSpace(c.Query("point_id")); raw != "" {
		parsed, parseErr := model.ParseMerchantAcceptancePointID(raw)
		if parseErr != nil {
			serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("invalid point_id: %w", parseErr)))
			return
		}

		pointID = &parsed
	}

	output, err := rs.paymentLink.List(c.Request.Context(), merchantpaymentlinkuc.ListInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		PointID:            pointID,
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
		serdser.SuccessCodeMerchantPaymentLinksListed,
		serdser.SuccessMessageMerchantPaymentLinksListed,
		items,
	)
}
