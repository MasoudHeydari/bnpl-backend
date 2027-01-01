package merchantparticipationrs

import (
	"github.com/gin-gonic/gin"
)

// getOnboardingDraft serves the trusted Development workspace.
//
//	@Summary Read the current private Merchant draft (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified merchant-wide workspace. Does not approve participation or enable sales.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Param application_id query string false "Resume an exact application belonging to the current merchant" format(uuid)
//	@Success 200 {object} onboardingDraftEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding/draft [get]
func (rs developmentOnboardingResource) getOnboardingDraft(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	id, ok := onboardingDraftIDQuery(c)
	if !ok {
		return
	}

	draft, err := rs.drafts.Read(c.Request.Context(), auth, id)
	sendOnboardingDraft(c, draft, err)
}
