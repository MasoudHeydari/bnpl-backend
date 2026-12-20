package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// RegisterDevelopmentPointAnnex registers only the legal workflow. An active
// Annex never activates an Acceptance Point.
func RegisterDevelopmentPointAnnex(
	router *gin.RouterGroup,
	uc *agreementuc.UseCase,
	merchant *agreementuc.MerchantAccess,
	sources agreementuc.PointAnnexDraftSources,
) {
	if !buildprofile.IsDevelopment() || uc == nil || merchant == nil ||
		sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return
	}

	rs := developmentPointAnnexResource{uc: uc, merchant: merchant, sources: sources}
	auth := middleware.AuthContext()
	admin := auth.RequireAny(permission.AgreementsManageAny)
	router.POST("/admin/agreements/point-annexes", admin, rs.reserve)
	router.POST("/admin/agreements/point-annexes/:id/issue", admin, rs.issue)
	router.POST("/admin/agreements/point-annexes/:id/activate", admin, rs.activate)
	router.POST("/merchant/point-annexes/:id/accept",
		auth.RequireAny(permission.AgreementsAcceptMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
		rs.accept,
	)
}

type developmentPointAnnexResource struct {
	uc       *agreementuc.UseCase
	merchant *agreementuc.MerchantAccess
	sources  agreementuc.PointAnnexDraftSources
}

type reservePointAnnexRequest struct {
	MerchantProfileID model.MerchantProfileID         `json:"merchant_profile_id" binding:"required" swaggertype:"string" format:"uuid"`
	PointID           model.MerchantAcceptancePointID `json:"point_id" binding:"required" swaggertype:"string" format:"uuid"`
	MasterID          model.AgreementID               `json:"master_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanID            model.FinancingPlanID           `json:"plan_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanVersionID     model.FinancingPlanVersionID    `json:"plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedApproval  int64                           `json:"expected_approval_revision" binding:"required,gt=0"`
	TemplateCode      string                          `json:"template_code" binding:"required"`
}

type pointAnnexDraftResponse struct {
	ID model.AgreementID `json:"id" swaggertype:"string" format:"uuid"`
}

type pointAnnexDraftEnvelope struct {
	Data pointAnnexDraftResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// Reserve an exact point Annex draft.
//
//	@Summary Reserve an exact point Annex draft (Development only)
//	@Tags Point Annex Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:agreements:manage:any)
//	@Param request body reservePointAnnexRequest true "Exact command intent"
//	@Success 200 {object} pointAnnexDraftEnvelope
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
//	@Router /api/v1/admin/agreements/point-annexes [post]
func (rs developmentPointAnnexResource) reserve(c *gin.Context) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var req reservePointAnnexRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	out, err := rs.uc.ReservePointAnnexDraft(c.Request.Context(), rs.sources, agreementuc.ReservePointAnnexDraftInput{
		CommandID: command, TemplateCode: req.TemplateCode, MasterID: req.MasterID, ExpectedApproval: req.ExpectedApproval,
		Scope: model.PointEligibilityScope{
			MerchantProfileID: req.MerchantProfileID, AcceptancePointID: req.PointID, PlanID: req.PlanID, PlanVersionID: req.PlanVersionID,
		},
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, pointAnnexDraftResponse{ID: out.ID})
}

// Issue the PDF for a reserved point Annex.
//
//	@Summary Issue the PDF for a reserved point Annex (Development only)
//	@Tags Point Annex Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:agreements:manage:any)
//	@Param id path string true "Agreement UUID" format(uuid)
//	@Success 200 {object} masterIssueEnvelope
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
//	@Router /api/v1/admin/agreements/point-annexes/{id}/issue [post]
func (rs developmentPointAnnexResource) issue(c *gin.Context) {
	id, ok := agreementIDParam(c, "id")
	if !ok {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	out, err := rs.uc.IssuePointAnnex(c.Request.Context(), rs.sources, agreementuc.IssuePointAnnexInput{CommandID: command, DraftID: id})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, masterDocument(out.Agreement))
}

// Acknowledge the exact point Annex.
//
//	@Summary Acknowledge the exact point Annex (Development only)
//	@Tags Point Annex Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:agreements:accept:merchant)
//	@Param id path string true "Agreement UUID" format(uuid)
//	@Param request body acceptMasterRequest true "Exact command intent"
//	@Success 200 {object} masterReceiptEnvelope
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
//	@Router /api/v1/merchant/point-annexes/{id}/accept [post]
func (rs developmentPointAnnexResource) accept(c *gin.Context) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return
	}

	id, ok := agreementIDParam(c, "id")
	if !ok {
		return
	}

	var req acceptMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	r, err := rs.merchant.RecordPointAnnexConsent(
		c.Request.Context(),
		merchantID,
		rs.sources.Points,
		command,
		model.PointTermsAcknowledgment{
			AgreementID: id, Accepted: req.Accepted, TemplateID: req.TemplateID, TemplateVersion: req.TemplateVersion,
			DocumentSHA256: req.DocumentSHA256,
		},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeAgreementAccepted, serdser.SuccessMessageAgreementAccepted, masterReceiptResponse{
		CommandID: r.CommandID, AgreementID: r.Agreement.ID, TemplateID: r.Agreement.TemplateID,
		TemplateVersion: r.Agreement.TemplateVersion, DocumentSHA256: r.Agreement.DocumentSHA256,
		AcknowledgedAt: r.AcknowledgedAt,
	})
}

// Independently activate a point Annex.
//
//	@Summary Independently activate a point Annex (Development only)
//	@Tags Point Annex Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Trusted subject" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:agreements:manage:any)
//	@Param id path string true "Agreement UUID" format(uuid)
//	@Param request body activateMasterRequest true "Exact command intent"
//	@Success 200 {object} masterIssueEnvelope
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
//	@Router /api/v1/admin/agreements/point-annexes/{id}/activate [post]
func (rs developmentPointAnnexResource) activate(c *gin.Context) {
	id, ok := agreementIDParam(c, "id")
	if !ok {
		return
	}

	var req activateMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	out, err := rs.uc.ActivatePointAnnex(c.Request.Context(), rs.sources, agreementuc.ActivatePointAnnexInput{
		CommandID: command, AgreementID: id, ConsentCommandID: req.ConsentCommandID,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, masterDocument(out.Agreement))
}
