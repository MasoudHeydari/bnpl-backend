package merchantparticipationrs

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

const onboardingDraftPath = "/merchant/onboarding/draft"

// RegisterDevelopmentOnboarding exposes only private draft progress; it
// grants no participation, contractual or checkout authority.
func RegisterDevelopmentOnboarding(router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts) {
	if drafts == nil {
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
	group.PUT("/sales-channel", rs.selectOnboardingChannel)
	group.POST("/seal", rs.sealOnboardingDraft)
	router.GET(
		"/merchant/onboarding/sales-channels",
		auth.RequireAny(permission.MerchantParticipationsReadMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.listOnboardingSalesChannels,
	)
}

type developmentOnboardingResource struct {
	drafts *merchantparticipationuc.OnboardingDrafts
}

// DevelopmentPointRepositories holds the exact persistence dependencies for binding a point.
type DevelopmentPointRepositories struct {
	Profiles            repo.MerchantProfile
	Points              repo.MerchantAcceptancePoint
	Plans               repo.FinancingPlan
	SchedulePointResume func(context.Context, repo.Tx, model.MerchantAcceptancePoint, time.Time) error
}

// RegisterDevelopmentPointBinding exposes the administrative binding command under the existing permission checks.
func RegisterDevelopmentPointBinding(
	router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts, repositories DevelopmentPointRepositories,
) {
	if drafts == nil || repositories.Profiles == nil || repositories.Points == nil {
		return
	}

	rs := developmentPointResource{drafts: drafts, repositories: repositories}
	router.POST("/admin/merchant/onboarding/acceptance-points/bind",
		middleware.AuthContext().RequireAny(permission.MerchantParticipationsManageAny), rs.bindPoint)
	if repositories.Plans != nil {
		router.POST("/admin/merchant/onboarding/acceptance-points/eligibility",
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

// RegisterDevelopmentPointActivation exposes automatic point activation under
// the same workspace and permission checks as the onboarding Wizard.
func RegisterDevelopmentPointActivation(router *gin.RouterGroup, activate AutoPointActivation) {
	if activate == nil {
		return
	}

	rs := pointActivationResource{activate: activate}
	auth := middleware.AuthContext()
	router.POST(
		"/merchant/acceptance-points/:acceptance_point_id/activate",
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

	router.POST("/merchant/participation-requests", submitMerchant, workspace, merchantWide, rs.submit)
	router.GET("/merchant/participation-requests", readMerchant, workspace, merchantWide, rs.listMine)
	router.GET("/merchant/participation-requests/:request_id", readMerchant, workspace, merchantWide, rs.getMine)

	router.GET("/merchant/participation/status", readMerchant, workspace, merchantWide, rs.getStatus)

	router.GET("/admin/merchant/participation-requests", readAny, rs.listAdmin)
	router.POST("/admin/merchant/participation-requests", submitAny, rs.adminSubmit)
	router.GET("/admin/merchant/participation-requests/:request_id", readAny, rs.getAdmin)
	router.POST("/admin/merchant/participation-requests/:request_id/review", manageAny, rs.startReview)
	router.POST("/admin/merchant/participation-requests/:request_id/approve", manageAny, rs.approve)
	router.POST("/admin/merchant/participation-requests/:request_id/reject", manageAny, rs.reject)
	router.POST("/admin/merchant/participation-requests/:request_id/activate", manageAny, rs.activate)
	router.POST("/admin/merchant/participation-requests/:request_id/suspend", manageAny, rs.suspend)
}

// RegisterOnboardingWizardStatus exposes only the scoped status projection in
// both application profiles alongside the point-based onboarding commands.
func RegisterOnboardingWizardStatus(router *gin.RouterGroup, reader *merchantparticipationuc.OnboardingWizardReader) {
	if reader == nil {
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

type pointLifecycleResource struct {
	drafts       *merchantparticipationuc.OnboardingDrafts
	repositories DevelopmentPointRepositories
}

func (rs pointLifecycleResource) suspensionSources() merchantparticipationuc.PointSuspensionSources {
	return merchantparticipationuc.PointSuspensionSources{
		Profiles:       rs.repositories.Profiles,
		Points:         rs.repositories.Points,
		ScheduleResume: rs.repositories.SchedulePointResume,
	}
}

type applicationCommandResource struct {
	drafts      *merchantparticipationuc.OnboardingDrafts
	reader      *merchantparticipationuc.OnboardingWizardReader
	advance     AdvanceOnboardingApplication
	review      ReviewOnboardingApplication
	list        ListOnboardingApplications
	selectPlans SelectOnboardingPlans
}

// AdvanceOnboardingApplication resumes the real, actor-scoped application.
type AdvanceOnboardingApplication func(context.Context, model.MerchantOnboardingDraftID) (merchantparticipationuc.OnboardingAdvanceOutput, error)

// ReviewOnboardingApplication records only the operator's exception decision.
type ReviewOnboardingApplication func(context.Context, merchantparticipationuc.ReviewOnboardingApplicationInput) (model.OnboardingApplicationReview, error)

// ListOnboardingApplications reads a bounded application queue.
type ListOnboardingApplications func(context.Context, permission.AuthContext, merchantparticipationuc.AdminListOnboardingInput) (merchantparticipationuc.AdminListOnboardingOutput, error)

// RegisterPointLifecycle exposes the exact independent merchant and admin
// lifecycle commands within the existing authenticated onboarding resource. No direct
// activation or broader workspace access is introduced.
func RegisterPointLifecycle(router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts, repositories DevelopmentPointRepositories) {
	if drafts == nil || repositories.Profiles == nil || repositories.Points == nil {
		return
	}

	rs := pointLifecycleResource{drafts: drafts, repositories: repositories}
	auth := middleware.AuthContext()
	router.GET(
		"/admin/merchant/acceptance-point-suspension-reviews",
		auth.RequireAny(permission.MerchantParticipationsReadAny),
		rs.listPointSuspensionReviewsAdmin,
	)
	router.GET(
		"/merchant/acceptance-points/:acceptance_point_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsReadMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.merchantPointGovernance,
	)
	router.GET(
		"/admin/merchant/acceptance-points/:acceptance_point_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsReadAny),
		rs.adminPointGovernance,
	)
	router.POST(
		"/merchant/acceptance-points/:acceptance_point_id/suspension-reviews",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.requestPointSuspensionReview,
	)
	router.POST(
		"/admin/merchant/acceptance-points/:acceptance_point_id/suspension-reviews/:review_id/decision",
		auth.RequireAny(permission.MerchantParticipationsManageAny),
		rs.resolvePointSuspensionReview,
	)
	router.POST(
		"/merchant/acceptance-points/:acceptance_point_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.merchantPointLifecycle,
	)
	router.POST(
		"/admin/merchant/acceptance-points/:acceptance_point_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsManageAny),
		rs.adminPointLifecycle,
	)
	router.POST(
		"/merchant/acceptance-points/:acceptance_point_id/financing-plans/:financing_plan_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.merchantPointPlanLifecycle,
	)
	router.POST(
		"/admin/merchant/acceptance-points/:acceptance_point_id/financing-plans/:financing_plan_id/lifecycle",
		auth.RequireAny(permission.MerchantParticipationsManageAny),
		rs.adminPointPlanLifecycle,
	)
}

// SelectOnboardingPlans validates only the merchant's exact plan version choices.
type SelectOnboardingPlans func(context.Context, model.MerchantOnboardingDraftID, uuid.UUID, []model.FinancingPlanVersionID) (merchantparticipationuc.OnboardingPlanSelectionOutput, error)

type ApplicationCommandOptions struct {
	Advance     AdvanceOnboardingApplication
	Review      ReviewOnboardingApplication
	List        ListOnboardingApplications
	SelectPlans SelectOnboardingPlans
}

// RegisterApplicationCommands attaches the real application operations. Keep
// read-any distinct from manage-any and require both merchant permissions on
// application advancement. Authorization is also checked within the UseCase.
func RegisterApplicationCommands(
	router *gin.RouterGroup,
	drafts *merchantparticipationuc.OnboardingDrafts,
	reader *merchantparticipationuc.OnboardingWizardReader,
	opts ApplicationCommandOptions,
) {
	if drafts == nil || reader == nil || opts.Advance == nil || opts.Review == nil || opts.List == nil || opts.SelectPlans == nil {
		return
	}

	rs := applicationCommandResource{drafts: drafts, reader: reader, advance: opts.Advance, review: opts.Review, list: opts.List, selectPlans: opts.SelectPlans}
	auth := middleware.AuthContext()
	router.POST(
		"/merchant/onboarding/applications/:application_id/advance",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		auth.RequireAny(permission.MerchantParticipationsReadMerchant),
		rs.advanceApplication,
	)
	router.POST(
		"/merchant/onboarding/applications/:application_id/financing-plans",
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		auth.RequireAny(permission.MerchantParticipationsReadMerchant),
		rs.selectOnboardingPlans,
	)

	admin := router.Group("/admin/merchant/onboarding/applications")
	read := auth.RequireAny(permission.MerchantParticipationsReadAny)
	manage := auth.RequireAny(permission.MerchantParticipationsManageAny)
	admin.GET("", read, rs.listOnboardingAdmin)
	admin.GET("/:application_id", read, rs.getOnboardingAdmin)
	admin.GET("/:application_id/reviews", read, rs.onboardingReviewHistory)
	admin.POST("/:application_id/review", manage, rs.reviewOnboardingApplication)
}
