package policymanagementrs

import (
	"github.com/gin-gonic/gin"
)

// publish handles POST /api/v1/admin/policies/{policy_id}/versions/{policy_version_id}/publish.
//
// @Summary Approve and publish a version
// @Description Requires bnpl:policies:publish:any.
// @Tags Policy Maker
// @Produce json
// @Security PermissionAuth
// @Accept json
// @Param x-auth-subject-id header string true "Authenticated administrator subject UUID issued by Identity Service" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID issued by Identity Service" format(uuid)
// @Param x-auth-context-id header string true "Authenticated auth-context UUID issued by Identity Service" format(uuid)
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:policies:publish:any)
// @Param X-Trace-Id header string false "Optional correlation header"
// @Param X-Request-Id header string false "Optional correlation header"
// @Param X-Correlation-Id header string false "Optional correlation header"
// @Param policy_id path string true "policy_id"
// @Param policy_version_id path string true "policy_version_id"
// @Param body body publishRequest true "Request body"
// @Success 200 {object} serdser.SuccessResponse{data=managedPolicyVersionResponse}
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
// @Router /api/v1/admin/policies/{policy_id}/versions/{policy_version_id}/publish [post]
func (r *resource) publish(c *gin.Context) {
	p, ok := id(c, "policy_id")
	if !ok {
		return
	}

	i, ok := id(c, "policy_version_id")
	if !ok {
		return
	}

	a, ok := actor(c)
	if !ok {
		return
	}

	in, ok := parsePublishInput(c)
	if !ok {
		return
	}

	v, e := r.uc.Publish(c.Request.Context(), p, i, in, a)
	result(c, toManagedPolicyVersionResponse(v), e, true)
}
