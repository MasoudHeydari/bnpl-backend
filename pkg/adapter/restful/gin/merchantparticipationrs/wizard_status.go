package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// RegisterOnboardingWizardStatus exposes only the scoped status projection in
// the same build profile as the point-based onboarding commands.
func RegisterOnboardingWizardStatus(router *gin.RouterGroup, reader *merchantparticipationuc.OnboardingWizardReader) {
	if !buildprofile.IsDevelopment() || reader == nil {
		return
	}

	auth := middleware.AuthContext()
	resource := onboardingWizardStatusResource{reader: reader}
	router.GET(
		"/merchant/onboarding/status",
		auth.RequireAny(permission.MerchantParticipationsReadMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		resource.get,
	)
}

type onboardingWizardStatusResource struct {
	reader *merchantparticipationuc.OnboardingWizardReader
}

type onboardingWizardStatusEnvelope struct {
	Data merchantparticipationuc.OnboardingWizardStatus `json:"data"`
	Meta serdser.SuccessMetaNoPagination                `json:"meta"`
}

// get reports persisted wizard progress without granting authority to sell.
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
//	@Success 200 {object} onboardingWizardStatusEnvelope
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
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
func (rs onboardingWizardStatusResource) get(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	c.Header("Cache-Control", "private, no-store")
	out, err := rs.reader.Get(c.Request.Context(), auth)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantOnboardingStatus,
		serdser.SuccessMessageMerchantOnboardingStatus,
		out,
	)
}
