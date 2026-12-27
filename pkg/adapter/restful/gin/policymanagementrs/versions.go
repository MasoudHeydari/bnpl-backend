package policymanagementrs

import (
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// versions handles GET /api/v1/admin/policies/{policy_id}/versions.
//
// @Summary List policy configuration versions
// @Description Requires bnpl:policies:read:any.
// @Tags Policy Maker
// @Produce json
// @Security PermissionAuth
// @Param x-auth-subject-id header string true "Authenticated administrator subject UUID issued by Identity Service" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID issued by Identity Service" format(uuid)
// @Param x-auth-context-id header string true "Authenticated auth-context UUID issued by Identity Service" format(uuid)
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:policies:read:any)
// @Param X-Trace-Id header string false "Optional correlation header"
// @Param X-Request-Id header string false "Optional correlation header"
// @Param X-Correlation-Id header string false "Optional correlation header"
// @Param policy_id path string true "policy_id"
// @Param limit query int false "Page size, 1 to 100"
// @Param after query int false "Exclusive keyset cursor"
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
// @Router /api/v1/admin/policies/{policy_id}/versions [get]
func (r *resource) versions(c *gin.Context) {
	p, ok := id(c, "policy_id")
	if !ok {
		return
	}

	a, e := strconv.Atoi(c.DefaultQuery("after", "0"))
	n, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if e != nil || err != nil || a < 0 || n < 1 || n > 100 {
		invalid(c, fmt.Errorf("invalid version page"))
		return
	}

	v, e2 := r.uc.ListVersions(c.Request.Context(), p, a, n)
	result(c, serdser.MapSlice(v, toManagedPolicyVersionResponse), e2, false)
}
