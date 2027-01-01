package creditallocationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
)

type resource struct {
	allocation         *creditallocationuc.UseCase
	importMaxItems     int
	importMaxBodyBytes int64
}

// RegisterOptions defines transport limits for administrative imports.
type RegisterOptions struct {
	ImportMaxItems     int
	ImportMaxBodyBytes int64
}

// Register attaches admin-only routes; all actor IDs are obtained from trusted
// authentication context, not from client-provided JSON.
func Register(router *gin.RouterGroup, uc *creditallocationuc.UseCase, opts RegisterOptions) {
	if uc == nil {
		return
	}
	rs := &resource{allocation: uc, importMaxItems: opts.ImportMaxItems, importMaxBodyBytes: opts.ImportMaxBodyBytes}
	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.CreditAllocationsReadAny)
	manage := auth.RequireAny(permission.CreditAllocationsManageAny)
	router.GET("/admin/credits/groups", read, rs.ListGroups)
	router.PUT("/admin/credits/groups/:group_code", manage, rs.PutGroup)
	router.GET("/admin/credits/eligibility-entries", read, rs.ListEligibility)
	router.GET("/admin/credits/eligibility-entries/:eligibility_id", read, rs.GetEligibility)
	router.PUT("/admin/credits/eligibility-entries", manage, rs.PutEligibility)
	router.POST("/admin/credits/eligibility-entries/import", manage, rs.ImportEligibility)
	router.GET("/admin/credits/allocation/rules", read, rs.ListRules)
	router.PUT("/admin/credits/allocation/rules", manage, rs.PutRule)
	router.GET("/admin/credits/allocation/defaults", read, rs.ListDefaults)
	router.PUT("/admin/credits/allocation/defaults", manage, rs.PutDefault)
	router.GET("/admin/credits/requests", auth.RequireAny(permission.CreditRequestsReadAny), rs.ListRequests)
}
