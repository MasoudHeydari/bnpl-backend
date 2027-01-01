package merchantparticipationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"net/http"
)

// resolvePointSuspensionReview governs one exact administrative suspension.
//
//	@Summary Resolve an acceptance point suspension review
//	@Tags Merchant Onboarding
//	@Produce json
//	@Accept json
//	@Param acceptance_point_id path string true "Exact Point UUID" format(uuid)
//	@Param review_id path string true "Exact review UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body resolvePointSuspensionReviewBody true "Exact suspension generation and review input"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:manage:any)
//	@Success 200 {object} pointSuspensionReviewEnvelope
//	@Failure 400,401,403,404,409,413,422,500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews/{review_id}/decision [post]
func (rs pointLifecycleResource) resolvePointSuspensionReview(c *gin.Context) {
	input, ok := toResolvePointSuspensionReviewInput(c)
	if !ok {
		return
	}
	out, err := rs.drafts.ResolvePointSuspensionReview(c.Request.Context(), rs.suspensionSources(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantPointSuspensionReviewResolved, serdser.SuccessMessageMerchantPointSuspensionReviewResolved, toPointSuspensionReviewResponse(out, true))
}
