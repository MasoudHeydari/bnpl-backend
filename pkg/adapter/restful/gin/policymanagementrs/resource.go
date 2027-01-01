package policymanagementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type resource struct{ uc *policymanagementuc.UseCase }

// Register mounts only on the gateway-authenticated API group. Permissions
// deliberately separate reading, authoring, approving and activating policies.
func Register(router *gin.RouterGroup, uc *policymanagementuc.UseCase) {
	if uc == nil {
		return
	}

	r := &resource{uc}
	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.PoliciesReadAny)
	manage := auth.RequireAny(permission.PoliciesManageAny)
	publish := auth.RequireAny(permission.PoliciesPublishAny)
	activate := auth.RequireAny(permission.PoliciesActivateAny)
	router.GET("/admin/policies/families", read, r.families)
	router.GET("/admin/decisions/:decision_id/reasons", auth.RequireAny(permission.DecisionsReadAny), r.decisionEvidence)
	router.POST("/admin/policies/families/:family_code/validate", manage, r.validate)
	router.POST("/admin/policies/families/:family_code/simulate", manage, r.simulate)
	router.POST("/admin/policies/families/:family_code/simulate-runtime", manage, r.simulateRuntime)
	router.GET("/admin/policies", read, r.list)
	router.POST("/admin/policies", manage, r.create)
	router.GET("/admin/policies/:policy_id", read, r.get)
	router.GET("/admin/policies/:policy_id/versions", read, r.versions)
	router.POST("/admin/policies/:policy_id/versions", manage, r.createVersion)
	router.GET("/admin/policies/:policy_id/versions/:policy_version_id", read, r.getVersion)
	router.PUT("/admin/policies/:policy_id/versions/:policy_version_id", manage, r.edit)
	router.POST("/admin/policies/:policy_id/versions/:policy_version_id/publish", publish, r.publish)
	router.GET("/admin/policies/assignments", read, r.assignments)
	router.POST("/admin/policies/assignments", activate, r.activate)
	router.POST("/admin/policies/assignments/reorder", activate, r.reorder)
	router.PUT("/admin/policies/assignments/:assignment_id/expiration", activate, r.expire)
}
