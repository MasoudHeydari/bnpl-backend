package merchantparticipationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"net/http"
)

// requestPointSuspensionReview governs one exact administrative suspension.
//
//	@Summary Request an acceptance point suspension review
//	@Tags Merchant Onboarding
//	@Produce json
//	@Accept json
//	@Param acceptance_point_id path string true "Exact Point UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body requestPointSuspensionReviewBody true "Exact suspension generation and review input"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Success 200 {object} pointSuspensionReviewEnvelope
//	@Failure 400,401,403,404,409,413,422,500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews [post]
func (rs pointLifecycleResource) requestPointSuspensionReview(c *gin.Context) {
	input, ok := toRequestPointSuspensionReviewInput(c)
	if !ok {
		return
	}
	out, err := rs.drafts.RequestPointSuspensionReview(c.Request.Context(), rs.suspensionSources(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantPointSuspensionReviewRequested, serdser.SuccessMessageMerchantPointSuspensionReviewRequested, toPointSuspensionReviewResponse(out, false))
}
