package policymanagementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// decisionEvidence handles authorized evidence retrieval.
//
// @Summary Read structured decision evidence
// @Description Requires bnpl:decisions:read:any.
// @Tags Policy Maker
// @Produce json
// @Security PermissionAuth
// @Param x-auth-subject-id header string true "Authenticated administrator subject UUID issued by Identity Service" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID issued by Identity Service" format(uuid)
// @Param x-auth-context-id header string true "Authenticated auth-context UUID issued by Identity Service" format(uuid)
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:decisions:read:any)
// @Param X-Trace-Id header string false "Optional correlation header"
// @Param X-Request-Id header string false "Optional correlation header"
// @Param X-Correlation-Id header string false "Optional correlation header"
// @Success 200 {object} serdser.SuccessResponse
// @Header 200 {string} X-Trace-Id "Always returned"
// @Header 200 {string} X-Request-Id "Always returned"
// @Header 200 {string} X-Correlation-Id "Always returned"
// @Failure 400 {object} serdser.ErrorResponse
// @Header 400 {string} X-Trace-Id "Always returned"
// @Header 400 {string} X-Request-Id "Always returned"
// @Header 400 {string} X-Correlation-Id "Always returned"
// @Failure 401 {object} serdser.ErrorResponse
// @Header 401 {string} X-Trace-Id "Always returned"
// @Header 401 {string} X-Request-Id "Always returned"
// @Header 401 {string} X-Correlation-Id "Always returned"
// @Failure 403 {object} serdser.ErrorResponse
// @Header 403 {string} X-Trace-Id "Always returned"
// @Header 403 {string} X-Request-Id "Always returned"
// @Header 403 {string} X-Correlation-Id "Always returned"
// @Failure 404 {object} serdser.ErrorResponse
// @Header 404 {string} X-Trace-Id "Always returned"
// @Header 404 {string} X-Request-Id "Always returned"
// @Header 404 {string} X-Correlation-Id "Always returned"
// @Failure 409 {object} serdser.ErrorResponse
// @Header 409 {string} X-Trace-Id "Always returned"
// @Header 409 {string} X-Request-Id "Always returned"
// @Header 409 {string} X-Correlation-Id "Always returned"
// @Failure 422 {object} serdser.ErrorResponse
// @Header 422 {string} X-Trace-Id "Always returned"
// @Header 422 {string} X-Request-Id "Always returned"
// @Header 422 {string} X-Correlation-Id "Always returned"
// @Failure 500 {object} serdser.ErrorResponse
// @Header 500 {string} X-Trace-Id "Always returned"
// @Header 500 {string} X-Request-Id "Always returned"
// @Header 500 {string} X-Correlation-Id "Always returned"
// @Param decision_id path string true "Decision UUID"
// @Router /api/v1/admin/policy/decisions/{decision_id}/reasons [get]
func (r *resource) decisionEvidence(c *gin.Context) {
	v, ok := id(c, "decision_id")
	if !ok {
		return
	}

	rows, err := r.uc.DecisionEvidence(c.Request.Context(), model.DecisionID(v))
	result(c, serdser.MapSlice(rows, toDecisionReasonResponse), err, false)
}
