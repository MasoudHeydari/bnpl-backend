package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// RegisterDevelopmentMaster connects the V1 workflow without altering the
// existing formal acceptance routes. Both application build profiles mount these routes when dependencies are available.
func RegisterDevelopmentMaster(
	router *gin.RouterGroup,
	uc *agreementuc.UseCase,
	merchant *agreementuc.MerchantAccess,
	drafts repo.MerchantOnboardingDraft,
) {
	if uc == nil || merchant == nil || drafts == nil {
		return
	}

	rs := developmentMasterResource{uc: uc, merchant: merchant, drafts: drafts}
	auth := middleware.AuthContext()
	workspace := auth.RequireMerchantWorkspace()
	allOutlets := auth.RequireAllMerchantOutlets()

	router.POST("/admin/master-agreements/issue", auth.RequireAny(permission.AgreementsManageAny), rs.issueMaster)
	router.POST("/admin/master-agreements/:agreement_id/activate", auth.RequireAny(permission.AgreementsManageAny), rs.activateMaster)
	router.GET("/merchant/master-agreements", auth.RequireAny(permission.AgreementsReadMerchant), workspace, allOutlets, rs.listMasterAgreements)
	router.POST("/merchant/master-agreements/:agreement_id/accept", auth.RequireAny(permission.AgreementsAcceptMerchant), workspace, allOutlets, rs.acceptMaster)
}

type developmentMasterResource struct {
	uc       *agreementuc.UseCase
	merchant *agreementuc.MerchantAccess
	drafts   repo.MerchantOnboardingDraft
}

// RegisterDevelopmentPointAnnex registers only the legal workflow. An active
// Annex never activates an Acceptance Point.
func RegisterDevelopmentPointAnnex(
	router *gin.RouterGroup,
	uc *agreementuc.UseCase,
	merchant *agreementuc.MerchantAccess,
	sources agreementuc.PointAnnexDraftSources,
) {
	if uc == nil || merchant == nil ||
		sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return
	}

	rs := developmentPointAnnexResource{uc: uc, merchant: merchant, sources: sources}
	auth := middleware.AuthContext()
	admin := auth.RequireAny(permission.AgreementsManageAny)
	router.POST("/admin/acceptance-point-annexes", admin, rs.reservePointAnnex)
	router.POST("/admin/acceptance-point-annexes/:agreement_id/issue", admin, rs.issuePointAnnex)
	router.POST("/admin/acceptance-point-annexes/:agreement_id/activate", admin, rs.activatePointAnnex)
	router.POST("/merchant/acceptance-point-annexes/:agreement_id/accept",
		auth.RequireAny(permission.AgreementsAcceptMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.acceptPointAnnex,
	)
}

type developmentPointAnnexResource struct {
	uc       *agreementuc.UseCase
	merchant *agreementuc.MerchantAccess
	sources  agreementuc.PointAnnexDraftSources
}

type resource struct {
	uc       *agreementuc.UseCase
	merchant *agreementuc.MerchantAccess
}

// Register attaches the administrator, merchant, and business partner
// agreement routes. It mounts only on the gateway-authenticated API group;
// actor and signer identities always come from the trusted authentication
// context, never from request bodies.
//
// A nil use case registers nothing. A nil merchant access registers no
// merchant routes.
func Register(
	router *gin.RouterGroup,
	uc *agreementuc.UseCase,
	merchant *agreementuc.MerchantAccess,
) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc, merchant: merchant}

	auth := middleware.AuthContext()
	readAny := auth.RequireAny(permission.AgreementsReadAny)
	manageAny := auth.RequireAny(permission.AgreementsManageAny)

	router.GET("/admin/agreement-templates", readAny, rs.listTemplates)
	router.POST("/admin/agreement-templates", manageAny, rs.createTemplate)
	router.POST("/admin/agreement-templates/preview", manageAny, rs.previewTemplate)
	router.GET("/admin/agreement-templates/:template_id", readAny, rs.getTemplate)
	router.POST("/admin/agreement-templates/:template_id/versions", manageAny, rs.createVersion)
	router.POST("/admin/agreement-templates/:template_id/versions/:version/publish", manageAny, rs.publishVersion)
	router.POST("/admin/agreement-templates/:template_id/activate", manageAny, rs.activateTemplate)

	router.GET("/admin/agreements", readAny, rs.listAgreements)
	router.POST("/admin/agreements/generate", manageAny, rs.generate)
	router.GET("/admin/agreements/:agreement_id", readAny, rs.getAgreement)
	router.GET("/admin/agreements/:agreement_id/document", readAny, rs.adminDocument)
	router.GET("/admin/agreements/:agreement_id/artifact-inspection", readAny, rs.inspectArtifact)
	router.POST("/admin/agreements/:agreement_id/activate", manageAny, rs.activateAgreement)
	router.POST("/admin/agreements/:agreement_id/expire", manageAny, rs.expire)
	router.POST("/admin/agreements/:agreement_id/terminate", manageAny, rs.terminate)

	partnerRead := auth.RequireAny(permission.AgreementsReadAny, permission.AgreementsReadBusinessPartner)
	rs.registerSigningAuthorities(router)
	router.GET("/admin/business-partners/:business_partner_id/agreements", partnerRead, rs.partnerList)
	router.GET("/admin/business-partners/:business_partner_id/agreements/:agreement_id", partnerRead, rs.partnerGet)
	router.GET("/admin/business-partners/:business_partner_id/agreements/:agreement_id/document", partnerRead, rs.partnerDocument)
	router.POST(
		"/admin/business-partners/:business_partner_id/agreements/:agreement_id/accept",
		auth.RequireAny(permission.AgreementsAcceptBusinessPartner),
		rs.partnerAccept,
	)

	if merchant == nil {
		return
	}

	readMerchant := auth.RequireAny(permission.AgreementsReadMerchant)
	acceptMerchant := auth.RequireAny(permission.AgreementsAcceptMerchant)
	workspace := auth.RequireMerchantWorkspace()
	allOutlets := auth.RequireAllMerchantOutlets()

	router.GET("/merchant/agreements", readMerchant, workspace, allOutlets, rs.merchantList)
	router.GET("/merchant/agreements/:agreement_id", readMerchant, workspace, allOutlets, rs.merchantGet)
	router.GET("/merchant/agreements/:agreement_id/document", readMerchant, workspace, allOutlets, rs.merchantDocument)
	router.POST("/merchant/agreements/:agreement_id/accept", acceptMerchant, workspace, allOutlets, rs.merchantAccept)
}

func (rs *resource) registerSigningAuthorities(router *gin.RouterGroup) {
	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.SigningAuthoritiesReadAny)
	submit := auth.RequireAny(permission.SigningAuthoritiesManageAny)
	review := auth.RequireAny(permission.SigningAuthoritiesReviewAny)
	router.GET("/admin/signing-authorities", read, rs.listSigningAuthorities)
	router.POST("/admin/signing-authorities", submit, rs.submitSigningAuthority)
	router.GET("/admin/signing-authorities/:signing_authority_id", read, rs.getSigningAuthority)
	router.GET("/admin/signing-authorities/:signing_authority_id/document", read, rs.signingAuthorityDocument)
	router.POST("/admin/signing-authorities/:signing_authority_id/:action", review, rs.reviewSigningAuthority)
}
