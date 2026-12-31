package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// merchantPointLifecycle handles POST /api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle.
//
//	@Summary Change the exact Acceptance Point lifecycle
//	@Description Requires scoped Merchant submit permission and a verified ALL_OUTLETS workspace. Cannot remove an administrative suspension. Resume only returns to pending_readiness. Activation still requires all current prerequisites. Termination is final; neither operation affects existing purchases, balances or settlements.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Accept json
//	@Param acceptance_point_id path string true "Exact UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body pointLifecycleRequest true "Requested lifecycle status and expected revision"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Success 200 {object} pointLifecycleEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 413 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,413,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle [post]
func (rs pointLifecycleResource) merchantPointLifecycle(c *gin.Context) {

	input, ok := toPointLifecycleInput(c, false)
	if !ok {
		return
	}

	out, err := rs.drafts.TransitionPoint(c.Request.Context(), rs.repositories.Profiles, rs.repositories.Points, input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPointLifecycleUpdated,
		serdser.SuccessMessageMerchantPointLifecycleUpdated,
		toPointLifecycleResponse(out, "merchant"),
	)
}
