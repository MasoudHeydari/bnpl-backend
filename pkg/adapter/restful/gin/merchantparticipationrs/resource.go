package merchantparticipationrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

const onboardingDraftPath = "/merchant/onboarding-draft"

// RegisterDevelopmentOnboarding exposes only private draft progress; it
// grants no participation, contractual or checkout authority.
func RegisterDevelopmentOnboarding(router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts) {
	if !buildprofile.IsDevelopment() || drafts == nil {
		return
	}

	rs := developmentOnboardingResource{drafts: drafts}
	auth := middleware.AuthContext()
	group := router.Group(onboardingDraftPath,
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
	)
	group.POST("", rs.openOnboardingDraft)
	group.GET("", rs.getOnboardingDraft)
	group.PUT("/channel", rs.selectOnboardingChannel)
	group.POST("/seal", rs.sealOnboardingDraft)
}

type developmentOnboardingResource struct {
	drafts *merchantparticipationuc.OnboardingDrafts
}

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
		middleware.AuthContext().RequireAny(permission.MerchantParticipationsManageAny), rs.bindPoint)
	if repositories.Plans != nil {
		router.POST("/admin/merchant/onboarding-points/eligibility",
			middleware.AuthContext().RequireAny(permission.MerchantFinancingEligibilitiesManageAny),
			middleware.AuthContext().RequireAny(permission.MerchantPurchaseChannelEligibilitiesManageAny),
			rs.decidePointEligibility,
		)
	}
}

type developmentPointResource struct {
	drafts       *merchantparticipationuc.OnboardingDrafts
	repositories DevelopmentPointRepositories
}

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
		rs.activatePoint,
	)
}

type pointActivationResource struct{ activate AutoPointActivation }

type resource struct {
	uc *merchantparticipationuc.UseCase
}

// Register attaches the merchant and administrator participation routes. It
// mounts only on the gateway-authenticated API group. A nil use case registers
// nothing.
func Register(router *gin.RouterGroup, uc *merchantparticipationuc.UseCase) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc}

	auth := middleware.AuthContext()
	workspace := auth.RequireMerchantWorkspace()
	merchantWide := auth.RequireAllMerchantOutlets()
	submitMerchant := auth.RequireAny(permission.MerchantParticipationsSubmitMerchant)
	readMerchant := auth.RequireAny(permission.MerchantParticipationsReadMerchant)
	readAny := auth.RequireAny(permission.MerchantParticipationsReadAny)
	manageAny := auth.RequireAny(permission.MerchantParticipationsManageAny)
	submitAny := auth.RequireAny(permission.MerchantParticipationsSubmitAny)

	router.POST("/merchant/participations", submitMerchant, workspace, merchantWide, rs.submit)
	router.GET("/merchant/participations", readMerchant, workspace, merchantWide, rs.listMine)
	router.GET("/merchant/participations/:id", readMerchant, workspace, merchantWide, rs.getMine)

	router.GET("/merchant/participation/status", readMerchant, workspace, merchantWide, rs.getStatus)

	router.GET("/admin/merchant/participations", readAny, rs.listAdmin)
	router.POST("/admin/merchant/participations", submitAny, rs.adminSubmit)
	router.GET("/admin/merchant/participations/:id", readAny, rs.getAdmin)
	router.POST("/admin/merchant/participations/:id/review", manageAny, rs.startReview)
	router.POST("/admin/merchant/participations/:id/approve", manageAny, rs.approve)
	router.POST("/admin/merchant/participations/:id/reject", manageAny, rs.reject)
	router.POST("/admin/merchant/participations/:id/activate", manageAny, rs.activate)
	router.POST("/admin/merchant/participations/:id/suspend", manageAny, rs.suspend)
}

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
		resource.getWizardStatus,
	)
}

type onboardingWizardStatusResource struct {
	reader *merchantparticipationuc.OnboardingWizardReader
}
