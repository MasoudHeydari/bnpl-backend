package merchantsettlementrs

import (
	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

type resource struct {
	reader *merchantsettlementuc.Reader
}

// Register attaches the merchant commission and settlement plan read routes to
// the gateway-authenticated API RouterGroup (typically /api/v1).
//
// Admin routes require the :any permissions. Merchant routes require the
// :merchant permissions, a validated merchant workspace, and a merchant-wide
// outlet scope because commission and settlement money is merchant-level data.
// A nil reader registers nothing.
func Register(router *gin.RouterGroup, reader *merchantsettlementuc.Reader) {
	if reader == nil {
		return
	}

	rs := &resource{reader: reader}
	authMW := middleware.AuthContext()

	router.GET(
		"/admin/contracts/:contract_id/merchant-commission",
		authMW.RequireAny(permission.MerchantCommissionsReadAny),
		rs.AdminGetCommission,
	)
	router.GET(
		"/admin/contracts/:contract_id/merchant-settlement-plan",
		authMW.RequireAny(permission.MerchantSettlementsReadAny),
		rs.AdminGetSettlementPlan,
	)

	workspace := authMW.RequireMerchantWorkspace()
	allOutlets := authMW.RequireAllMerchantOutlets()

	router.GET(
		"/merchant/contracts/:contract_id/commission",
		authMW.RequireAny(permission.MerchantCommissionsReadMerchant),
		workspace,
		allOutlets,
		rs.MerchantGetCommission,
	)
	router.GET(
		"/merchant/contracts/:contract_id/settlement-plan",
		authMW.RequireAny(permission.MerchantSettlementsReadMerchant),
		workspace,
		allOutlets,
		rs.MerchantGetSettlementPlan,
	)
}
