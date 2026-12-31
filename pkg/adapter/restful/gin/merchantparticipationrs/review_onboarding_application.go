package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// reviewOnboardingApplication handles POST /api/v1/admin/merchant/onboarding/applications/{application_id}/review.
//
//	@Summary Decide an application exception
//	@Description Requires administrative participation management permission. Approve or retry authorizes resuming the ordinary checks; reject stops only the exact application. The operator cannot accept legal terms, grant eligibility, activate an Acceptance Point or authorize a financial commitment.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Accept json
//	@Param application_id path string true "Exact UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body adminOnboardingReviewRequest true "Exact merchant, review revision, action and reason"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:manage:any)
//	@Success 200 {object} adminOnboardingReviewEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 413 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,413,422,500,503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500,503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500,503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding/applications/{application_id}/review [post]
func (rs applicationCommandResource) reviewOnboardingApplication(c *gin.Context) {

	input, ok := toAdminOnboardingReviewInput(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.review(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingReviewed,
		serdser.SuccessMessageMerchantOnboardingReviewed,
		toAdminOnboardingReviewResponse(out),
	)

}
