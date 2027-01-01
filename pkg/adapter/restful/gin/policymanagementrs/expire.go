package policymanagementrs

import (
	"github.com/gin-gonic/gin"
)

// expire handles PUT /api/v1/admin/policies/assignments/{assignment_id}/expiration.
//
// @Summary Shorten an assignment interval
// @Description Requires bnpl:policies:activate:any.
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
// @Param assignment_id path string true "assignment_id"
// @Param body body expireRequest true "Request body"
// @Success 200 {object} serdser.SuccessResponse{data=managedPolicyAssignmentResponse}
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
// @Router /api/v1/admin/policies/assignments/{assignment_id}/expiration [put]
func (r *resource) expire(c *gin.Context) {
	i, ok := id(c, "assignment_id")
	if !ok {
		return
	}

	a, ok := actor(c)
	if !ok {
		return
	}

	in, ok := parseExpireInput(c)
	if !ok {
		return
	}

	v, e := r.uc.Expire(c.Request.Context(), i, in, a)
	result(c, toManagedPolicyAssignmentResponse(v), e, true)
}
