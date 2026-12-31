package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// listOnboardingAdmin handles GET /api/v1/admin/merchant/onboarding/applications.
//
//	@Summary List Merchant onboarding applications
//	@Description Requires administrative participation read permission. Filters are evaluated on a bounded keyset page; a sparse or empty page can carry a continuation cursor. Agreement metadata is restricted unless agreements read-any permission is also present.
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param external_merchant_id query string false "Filter by external Merchant UUID" format(uuid)
//	@Param stage query string false "Filter by current wizard stage"
//	@Param status query string false "Filter by application status" Enums(draft,submitted,complete,blocked,review_required,retryable,rejected,retry_approved)
//	@Param limit query int false "Maximum candidates per page" minimum(1) maximum(100)
//	@Param after_id query string false "Last scanned application UUID" format(uuid)
//	@Param after_created_at query string false "Last scanned creation time RFC3339Nano"
//	@Param order query string false "Keyset order" Enums(asc,desc)
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:any)
//	@Success 200 {object} adminOnboardingListEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,422,500,503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,422,500,503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,422,500,503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding/applications [get]
func (rs applicationCommandResource) listOnboardingAdmin(c *gin.Context) {

	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	input, ok := toAdminOnboardingListInput(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.list(c.Request.Context(), auth, input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.SerKeyset(c, http.StatusOK, serdser.SuccessCodeMerchantOnboardingStatus, serdser.SuccessMessageMerchantOnboardingStatus, toAdminOnboardingPage(out))

}
