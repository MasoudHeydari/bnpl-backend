package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// listOnboardingSalesChannels lists Merchant-owned channels without mutation.
//
// @Summary List Merchant onboarding sales channels
// @Description Requires bnpl:merchant:participations:read:merchant and a verified ALL_OUTLETS workspace. Returns the current Merchant reference page including inactive and retired channels; only active channels can be selected. Listing does not authorize activation or purchase.
// @Tags Merchant Onboarding Development
// @Produce json
// @Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
// @Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
// @Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
// @Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:merchant)
// @Param page_size query integer false "Page size (default 50, maximum 100)"
// @Param page_token query string false "Opaque Merchant page token"
// @Success 200 {object} onboardingSalesChannelsEnvelope
// @Failure 400 {object} serdser.ErrorResponse
// @Failure 401 {object} serdser.ErrorResponse
// @Failure 403 {object} serdser.ErrorResponse
// @Failure 404 {object} serdser.ErrorResponse
//
//	@Failure 422 {object} serdser.ErrorResponse
//
// @Failure 500 {object} serdser.ErrorResponse
// @Failure 503 {object} serdser.ErrorResponse
// @Header 200,400,401,403,404,422,500,503 {string} X-Trace-Id "Returned by the trace middleware"
// @Header 200,400,401,403,404,422,500,503 {string} X-Request-Id "Returned by the trace middleware"
// @Header 200,400,401,403,404,422,500,503 {string} X-Correlation-Id "Returned by the trace middleware"
// @Security PermissionAuth
// @Router /api/v1/merchant/onboarding/sales-channels [get]
func (rs developmentOnboardingResource) listOnboardingSalesChannels(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	input, ok := toListOnboardingSalesChannelsInput(c)
	if !ok {
		return
	}

	page, err := rs.drafts.ListSalesChannels(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingSalesChannels,
		serdser.SuccessMessageMerchantOnboardingSalesChannels,
		toOnboardingSalesChannelsResponse(page),
	)
}
