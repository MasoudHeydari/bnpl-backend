package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// selectOnboardingPlans records the merchant's exact governed plan choices.
//
//	@Summary Select one or more eligible plan versions for an exact Merchant application
//	@Description Requires Merchant submit and read permissions and a verified ALL_OUTLETS workspace. This operation accepts only plan version IDs; BNPL determines all commercial limits and does not accept or activate an Annex or authorize a purchase.
//	@Tags Merchant Onboarding
//	@Accept json
//	@Produce json
//	@Param application_id path string true "Exact application UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body selectOnboardingPlansRequest true "Exact selected financing plan version UUIDs"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant,bnpl:merchant:participations:read:merchant)
//	@Success 200 {object} onboardingPlanSelectionEnvelope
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
//	@Router /api/v1/merchant/onboarding/applications/{application_id}/financing-plans [post]
func (rs applicationCommandResource) selectOnboardingPlans(c *gin.Context) {
	draft, command, versions, ok := toOnboardingPlanSelectionInput(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.selectPlans(c.Request.Context(), draft, command, versions)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingPlansSelected,
		serdser.SuccessMessageMerchantOnboardingPlansSelected,
		toOnboardingPlanSelectionResponse(out),
	)
}
