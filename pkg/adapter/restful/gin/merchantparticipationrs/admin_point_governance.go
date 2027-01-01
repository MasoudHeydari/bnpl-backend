package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// adminPointGovernance returns point-scoped governance evidence.
//
//	@Summary Read the governed acceptance point lifecycle and suspension reviews
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param acceptance_point_id path string true "Exact Point UUID" format(uuid)
//	@Param external_merchant_id query string true "Exact Merchant UUID" format(uuid)
//	@Param suspension_decision_id query string false "Exact historical suspension Decision UUID" format(uuid)
//	@Param before_generation query integer false "Previous suspension generation"
//	@Param before_revision query integer false "Previous lifecycle revision"
//	@Param before_requested_at query string false "Review pagination time"
//	@Param before_id query string false "Review pagination ID" format(uuid)
//	@Param limit query integer false "Page size"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:any)
//	@Success 200 {object} pointGovernanceEnvelope
//	@Failure 400,401,403,404,409,500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle [get]
func (rs pointLifecycleResource) adminPointGovernance(c *gin.Context) {
	input, ok := toPointGovernanceReadInput(c, true)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	out, err := rs.drafts.ReadPointGovernance(c.Request.Context(), rs.suspensionSources(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantPointGovernanceReturned, serdser.SuccessMessageMerchantPointGovernanceReturned, toPointGovernanceResponse(out, true))
}
