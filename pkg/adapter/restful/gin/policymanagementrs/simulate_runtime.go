package policymanagementrs

import (
	"github.com/gin-gonic/gin"
)

// simulateRuntime handles POST /api/v1/admin/policy/families/{family}/simulate-runtime.
//
// @Summary Simulate against active assignments
// @Description Requires bnpl:policies:manage:any. Dry-run production selection with an optional draft. Returns applicability, conflict and denial evidence without mutating state.
// @Tags Policy Maker
// @Produce json
// @Security PermissionAuth
// @Accept json
// @Param x-auth-subject-id header string true "Authenticated administrator subject UUID issued by Identity Service" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID issued by Identity Service" format(uuid)
// @Param x-auth-context-id header string true "Authenticated auth-context UUID issued by Identity Service" format(uuid)
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:policies:manage:any)
// @Param X-Trace-Id header string false "Optional correlation header"
// @Param X-Request-Id header string false "Optional correlation header"
// @Param X-Correlation-Id header string false "Optional correlation header"
// @Param family path string true "family"
// @Param body body runtimeSimulationRequest true "Request body"
// @Success 200 {object} serdser.SuccessResponse{data=runtimeSimulationResultResponse}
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
// @Failure 503 {object} serdser.ErrorResponse
// @Header 503 {string} X-Trace-Id "Always returned"
// @Header 503 {string} X-Request-Id "Always returned"
// @Header 503 {string} X-Correlation-Id "Always returned"
// @Router /api/v1/admin/policy/families/{family}/simulate-runtime [post]
func (r *resource) simulateRuntime(c *gin.Context) {
	var req runtimeSimulationRequest
	if !bind(c, &req) {
		return
	}

	in := toRuntimeSimulationInput(req)

	v, e := r.uc.SimulateRuntime(c.Request.Context(), c.Param("family"), in)
	result(c, toRuntimeSimulationResultResponse(v), e, false)
}
