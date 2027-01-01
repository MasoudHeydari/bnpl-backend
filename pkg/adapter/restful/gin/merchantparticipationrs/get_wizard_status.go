package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// getWizardStatus reports persisted wizard progress without granting authority to sell.
//
//	@Summary Get point-based Merchant onboarding status (Development only)
//	@Description Requires bnpl:merchant:participations:read:merchant and a verified ALL_OUTLETS workspace. Historical onboarding completion and usable published links are independent of observed current readiness.
//	@Description For the selected active Point this endpoint may refresh commercial/legal evidence and read FC destination readiness. Observations do not authorize a purchase or reserve a destination. Link issuance still requires separate permission.
//	@Description Offered agreement metadata also requires bnpl:agreements:read:merchant; unoffered drafts are never returned.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:merchant)
//	@Param application_id query string false "Read an exact application belonging to the current merchant" format(uuid)
//	@Success 200 {object} onboardingWizardStatusEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 400,404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 400,404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 400,404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding/status [get]
func (rs onboardingWizardStatusResource) getWizardStatus(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	draftID, ok := onboardingDraftIDQuery(c)
	if !ok {
		return
	}

	out, err := rs.reader.Get(c.Request.Context(), auth, draftID)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingStatus,
		serdser.SuccessMessageMerchantOnboardingStatus,
		toOnboardingWizardStatusResponse(out),
	)
}
