package merchantparticipationrs

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// AutoPointActivation is the internal, merchant-scoped progression command.
type AutoPointActivation func(context.Context, merchantparticipationuc.AutoActivatePointInput) (merchantparticipationuc.AutoActivatePointOutput, error)

// RegisterDevelopmentPointActivation exposes automatic point activation only
// in the same Development profile as the onboarding Wizard.
func RegisterDevelopmentPointActivation(router *gin.RouterGroup, activate AutoPointActivation) {
	if !buildprofile.IsDevelopment() || activate == nil {
		return
	}

	rs := pointActivationResource{activate: activate}
	auth := middleware.AuthContext()
	router.POST(
		"/merchant/onboarding/points/:point_id/activate",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.run,
	)
}

type pointActivationResource struct{ activate AutoPointActivation }

type pointActivationRequest struct {
	ExpectedRevision *int64 `json:"expected_revision" binding:"required,gte=0"`
}

type pointActivationEnvelope struct {
	Data merchantparticipationuc.AutoActivatePointOutput `json:"data"`
	Meta serdser.SuccessMetaNoPagination                 `json:"meta"`
}

// run advances an exact Point after existing legal and commercial approvals.
//
//	@Summary Evaluate and activate this Merchant Point (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified ALL_OUTLETS workspace. This only records the exact Point activation; it never creates a Payment Link or starts a payment.
//	@Tags Merchant Onboarding Development
//	@Accept json
//	@Produce json
//	@Param point_id path string true "Acceptance Point UUID" format(uuid)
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
//	@Router /api/v1/merchant/onboarding/points/{point_id}/activate [post]
func (rs pointActivationResource) run(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	point, err := model.ParseMerchantAcceptancePointID(c.Param("point_id"))
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(err))
		return
	}

	var req pointActivationRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	out, err := rs.activate(c.Request.Context(), merchantparticipationuc.AutoActivatePointInput{
		CommandID: command, PointID: point, ExpectedRevision: *req.ExpectedRevision, Auth: auth,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantOnboardingPointActivated, serdser.SuccessMessageMerchantOnboardingPointActivated, out)
}
