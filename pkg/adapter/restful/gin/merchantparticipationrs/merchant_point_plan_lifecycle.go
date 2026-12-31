package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// merchantPointPlanLifecycle controls only the merchant axis of a Point's stable plan.
//
// @Summary Change one Point plan control
// @Description Does not change the Point security revision, eligibility, consent or previous financial operations. Clearing this control cannot clear the other authority's control.
// @Tags Merchant Onboarding
// @Produce json
// @Accept json
// @Param acceptance_point_id path string true "Exact point UUID" format(uuid)
// @Param financing_plan_id path string true "Stable plan UUID" format(uuid)
// @Param Idempotency-Key header string true "Stable command UUID" format(uuid)
// @Param request body pointPlanLifecycleRequest true "Expected control revision, blocked and reason"
// @Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
// @Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
// @Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
// @Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
// @Success 200 {object} pointPlanLifecycleEnvelope
// @Failure 400 {object} serdser.ErrorResponse
// @Failure 401 {object} serdser.ErrorResponse
// @Failure 403 {object} serdser.ErrorResponse
// @Failure 404 {object} serdser.ErrorResponse
// @Failure 409 {object} serdser.ErrorResponse
// @Failure 413 {object} serdser.ErrorResponse
// @Failure 422 {object} serdser.ErrorResponse
// @Failure 500 {object} serdser.ErrorResponse
// @Header 200,400,401,403,404,409,413,422,500 {string} X-Trace-Id "Returned by the trace middleware"
// @Header 200,400,401,403,404,409,413,422,500 {string} X-Request-Id "Returned by the trace middleware"
// @Header 200,400,401,403,404,409,413,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
// @Security PermissionAuth
// @Router /api/v1/merchant/acceptance-points/{acceptance_point_id}/financing-plans/{financing_plan_id}/lifecycle [post]
func (rs pointLifecycleResource) merchantPointPlanLifecycle(c *gin.Context) {
	input, ok := toPointPlanLifecycleInput(c, false)
	if !ok {
		return
	}

	out, err := rs.drafts.TransitionPointPlan(c.Request.Context(), toPointPlanLifecycleSources(rs.repositories), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPointLifecycleUpdated,
		serdser.SuccessMessageMerchantPointLifecycleUpdated,
		toPointPlanLifecycleResponse(out),
	)
}
