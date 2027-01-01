package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// advanceApplication handles POST /api/v1/merchant/onboarding/applications/{application_id}/advance.
//
//	@Summary Advance an exact Merchant onboarding application
//	@Description Requires Merchant submit and read permissions and a verified ALL_OUTLETS workspace. Resumes real durable stages until an actor-controlled consent, plan, publication or review step; never simulates or posts financial outcomes.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param application_id path string true "Exact UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant,bnpl:merchant:participations:read:merchant)
//	@Success 200 {object} onboardingAdvanceEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,409,500,503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,500,503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,409,500,503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding/applications/{application_id}/advance [post]
func (rs applicationCommandResource) advanceApplication(c *gin.Context) {

	draft, ok := applicationDraftIDParam(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.advance(c.Request.Context(), draft)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingAdvanced,
		serdser.SuccessMessageMerchantOnboardingAdvanced,
		toOnboardingAdvanceResponse(out),
	)

}
