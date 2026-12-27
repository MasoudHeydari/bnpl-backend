package policymanagementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// reorder handles POST /api/v1/admin/policy/assignments/reorder.
//
// @Summary Atomically reorder effective assignments
// @Description Requires bnpl:policies:activate:any. Every item must belong to the request family, scope and subject_id (scope defaults to global and subject_id to *); cross-subject reorders are rejected with 409.
// @Tags Policy Maker
// @Produce json
// @Security PermissionAuth
// @Accept json
// @Param x-auth-subject-id header string true "Authenticated administrator subject UUID issued by Identity Service" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID issued by Identity Service" format(uuid)
// @Param x-auth-context-id header string true "Authenticated auth-context UUID issued by Identity Service" format(uuid)
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:policies:activate:any)
// @Param X-Trace-Id header string false "Optional correlation header"
// @Param X-Request-Id header string false "Optional correlation header"
// @Param X-Correlation-Id header string false "Optional correlation header"
// @Param body body reorderRequest true "Request body"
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
// @Router /api/v1/admin/policy/assignments/reorder [post]
func (r *resource) reorder(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}

	var req reorderRequest
	if !bind(c, &req) {
		return
	}

	in := toReorderInput(req)

	v, e := r.uc.Reorder(c.Request.Context(), in, a)
	result(c, serdser.MapSlice(v, toManagedPolicyAssignmentResponse), e, true)
}
