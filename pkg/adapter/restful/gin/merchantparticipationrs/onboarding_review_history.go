package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// onboardingReviewHistory handles GET /api/v1/admin/merchant/onboarding/applications/{application_id}/reviews.
//
//	@Summary Read immutable application review audit history
//	@Description Requires administrative participation read permission. Returns actor, reason and exact application revision audit data; no provider payload or secrets.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param application_id path string true "Exact UUID" format(uuid)
//	@Param external_merchant_id query string true "Exact external Merchant UUID" format(uuid)
//	@Param before_revision query int false "Exclusive previous-revision cursor" minimum(1)
//	@Param limit query int false "Page size" minimum(1) maximum(100)
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:any)
//	@Success 200 {object} adminOnboardingReviewHistoryEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,422,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,422,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding/applications/{application_id}/reviews [get]
func (rs applicationCommandResource) onboardingReviewHistory(c *gin.Context) {

	input, ok := toAdminOnboardingReviewHistoryInput(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.drafts.AdminReviewHistory(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingStatus,
		serdser.SuccessMessageMerchantOnboardingStatus,
		toAdminOnboardingReviewHistoryResponse(out),
	)

}
