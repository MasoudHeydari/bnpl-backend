package financingplanrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
)

type resource struct {
	uc *financingplanuc.UseCase
}

// Register attaches the administrative Financing Plan routes. It mounts only
// on the gateway-authenticated API group; actor identities always come from
// the trusted authentication context, never from request bodies. A nil use
// case registers nothing.
func Register(router *gin.RouterGroup, uc *financingplanuc.UseCase) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc}

	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.FinancingPlansReadAny)
	manage := auth.RequireAny(permission.FinancingPlansManageAny)

	router.GET("/admin/financing-plans", read, rs.list)
	router.POST("/admin/financing-plans", manage, rs.create)
	router.GET("/admin/financing-plans/:financing_plan_id", read, rs.get)
	router.POST("/admin/financing-plans/:financing_plan_id/versions", manage, rs.createVersion)
	router.GET("/admin/financing-plans/:financing_plan_id/versions/:financing_plan_version_id", read, rs.getVersion)
	router.POST("/admin/financing-plans/:financing_plan_id/versions/:financing_plan_version_id/publish", manage, rs.publish)
	router.POST("/admin/financing-plans/:financing_plan_id/versions/:financing_plan_version_id/activate", manage, rs.activate)
	router.POST("/admin/financing-plans/:financing_plan_id/retire", manage, rs.retire)
}
