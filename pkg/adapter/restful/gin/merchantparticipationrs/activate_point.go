package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// activatePoint advances an exact Point after existing legal and commercial approvals.
//
//	@Summary Evaluate and activate this Merchant Point (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified ALL_OUTLETS workspace. This only records the exact Point activation; it never creates a Payment Link or starts a payment.
//	@Tags Merchant Onboarding Development
//	@Accept json
//	@Produce json
//	@Param acceptance_point_id path string true "Acceptance Point UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body pointActivationRequest true "Exact lifecycle revision"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Success 200 {object} pointActivationEnvelope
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
//	@Router /api/v1/merchant/acceptance-points/{acceptance_point_id}/activate [post]
func (rs pointActivationResource) activatePoint(c *gin.Context) {
	input, ok := toActivatePointInput(c)
	if !ok {
		return
	}

	out, err := rs.activate(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantOnboardingPointActivated, serdser.SuccessMessageMerchantOnboardingPointActivated, toAutoActivatePointOutputResponse(out))
}
