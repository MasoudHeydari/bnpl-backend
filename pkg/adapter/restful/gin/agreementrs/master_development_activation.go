package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

type activateMasterRequest struct {
	ConsentCommandID uuid.UUID `json:"consent_command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

// activate takes an independent decision on a Master acknowledgement.
//
//	@Summary Activate an acknowledged Merchant Master (Development only)
//	@Description Requires bnpl:agreements:manage:any, a verified individual receipt and an independent approver. Does not activate sales or an Annex.
//	@Tags Merchant Master Development
//	@Accept json
//	@Produce json
//	@Param id path string true "Agreement UUID" format(uuid)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body activateMasterRequest true "Exact consent receipt"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:agreements:manage:any)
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
//	@Router /api/v1/admin/agreements/merchant-master/{id}/activate [post]
func (rs developmentMasterResource) activate(c *gin.Context) {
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

	out, err := rs.uc.ActivateMerchantMaster(c.Request.Context(), agreementuc.ActivateMerchantMasterInput{
		CommandID: command, AgreementID: id, ConsentCommandID: req.ConsentCommandID,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, masterDocument(out.Agreement))
}
