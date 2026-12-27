package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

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
func (rs developmentPointAnnexResource) issuePointAnnex(c *gin.Context) {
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
