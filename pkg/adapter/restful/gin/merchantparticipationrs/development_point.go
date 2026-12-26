package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// DevelopmentPointRepositories holds the exact persistence dependencies for binding a point.
type DevelopmentPointRepositories struct {
	Profiles repo.MerchantProfile
	Points   repo.MerchantAcceptancePoint
	Plans    repo.FinancingPlan
}

// RegisterDevelopmentPointBinding exposes the administrative binding command in Development only.
func RegisterDevelopmentPointBinding(
	router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts, repositories DevelopmentPointRepositories,
) {
	if !buildprofile.IsDevelopment() || drafts == nil || repositories.Profiles == nil || repositories.Points == nil {
		return
	}

	rs := developmentPointResource{drafts: drafts, repositories: repositories}
	router.POST("/admin/merchant/onboarding-points/bind",
		middleware.AuthContext().RequireAny(permission.MerchantParticipationsManageAny), rs.bind)
	if repositories.Plans != nil {
		router.POST("/admin/merchant/onboarding-points/eligibility",
			middleware.AuthContext().RequireAny(permission.MerchantFinancingEligibilitiesManageAny),
			middleware.AuthContext().RequireAny(permission.MerchantPurchaseChannelEligibilitiesManageAny),
			rs.decideEligibility,
		)
	}
}

type developmentPointResource struct {
	drafts       *merchantparticipationuc.OnboardingDrafts
	repositories DevelopmentPointRepositories
}

type bindDevelopmentPointRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftID       model.MerchantOnboardingDraftID `json:"draft_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftRevision int64                           `json:"draft_revision" binding:"required,gt=0"`
}

type developmentPointResponse struct {
	ID     model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Status model.MerchantAcceptancePointStatus `json:"status" swaggertype:"string"`
}

type developmentPointEnvelope struct {
	Data developmentPointResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// bind binds one sealed submission to a pending point only.
//
//	@Summary Bind a pending Merchant acceptance point (Development only)
//	@Description Requires bnpl:merchant:participations:manage:any. Does not approve terms, activate an agreement or authorize a sale.
//	@Tags Merchant Onboarding Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body bindDevelopmentPointRequest true "Exact sealed draft and owner"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:manage:any)
//	@Success 200 {object} developmentPointEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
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
//	@Header 409 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding-points/bind [post]
func (rs developmentPointResource) bind(c *gin.Context) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var input bindDevelopmentPointRequest
	if !serdser.Bind(c, &input, binding.JSON) {
		return
	}

	point, err := rs.drafts.BindSealedPoint(c.Request.Context(), rs.repositories.Profiles, rs.repositories.Points,
		merchantparticipationuc.BindOnboardingPointInput{
			CommandID: command, MerchantID: input.MerchantID, DraftID: input.DraftID, DraftRevision: input.DraftRevision,
		})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantOnboardingPointBound, serdser.SuccessMessageMerchantOnboardingPointBound,
		developmentPointResponse{ID: point.ID, Status: point.Status})
}
