package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// getOnboardingAdmin handles GET /api/v1/admin/merchant/onboarding/applications/{application_id}.
//
//	@Summary Read an exact Merchant onboarding application
//	@Description Requires administrative participation read permission and exact Merchant/application identity. Does not call providers. Agreement metadata requires agreements read-any permission.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param application_id path string true "Exact UUID" format(uuid)
//	@Param external_merchant_id query string true "Exact external Merchant UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:any)
//	@Success 200 {object} adminOnboardingDetailEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,404,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,404,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding/applications/{application_id} [get]
func (rs applicationCommandResource) getOnboardingAdmin(c *gin.Context) {

	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	owner, ok := adminOnboardingMerchantParam(c)
	if !ok {
		return
	}

	draft, ok := applicationDraftIDParam(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.reader.AdminGetApplication(c.Request.Context(), auth, owner, draft)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingStatus,
		serdser.SuccessMessageMerchantOnboardingStatus,
		toAdminOnboardingDetailResponse(out),
	)

}
