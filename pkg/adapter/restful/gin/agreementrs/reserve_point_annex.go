package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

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
func (rs developmentPointAnnexResource) reservePointAnnex(c *gin.Context) {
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
