package merchanteligibilityrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

type resource struct {
	uc *merchanteligibilityuc.UseCase
}

// Register attaches the merchant and administrator eligibility routes. It
// mounts only on the gateway-authenticated API group. A nil use case registers
// nothing.
func Register(router *gin.RouterGroup, uc *merchanteligibilityuc.UseCase) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc}

	auth := middleware.AuthContext()
	workspace := auth.RequireMerchantWorkspace()
	merchantWide := auth.RequireAllMerchantOutlets()
	readFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesReadMerchant)
	requestFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesRequestMerchant)
	readChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesReadMerchant)
	requestChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesRequestMerchant)
	manageFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesManageAny)
	manageChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesManageAny)

	router.GET("/merchant/financing-eligibilities", readFinancing, workspace, rs.listCatalog)
	router.POST("/merchant/financing-eligibilities", requestFinancing, workspace, merchantWide, rs.requestFinancing)
	router.GET("/merchant/purchase-channel-eligibilities", readChannel, workspace, rs.listChannels)
	router.POST("/merchant/purchase-channel-eligibilities", requestChannel, workspace, merchantWide, rs.requestChannel)

	router.POST("/admin/merchant/financing-eligibilities/:merchant_profile_id/financing-plans/:financing_plan_id/approve", manageFinancing, rs.approveFinancing)
	router.POST("/admin/merchant/financing-eligibilities/:merchant_profile_id/financing-plans/:financing_plan_id/reject", manageFinancing, rs.rejectFinancing)
	router.POST("/admin/merchant/financing-eligibilities/:merchant_profile_id/financing-plans/:financing_plan_id/suspend", manageFinancing, rs.suspendFinancing)
	router.POST("/admin/merchant/financing-eligibilities/:merchant_profile_id/financing-plans/:financing_plan_id/revoke", manageFinancing, rs.revokeFinancing)
	router.POST("/admin/merchant/purchase-channel-eligibilities/:merchant_profile_id/channels/:purchase_channel/approve", manageChannel, rs.approveChannel)
	router.POST("/admin/merchant/purchase-channel-eligibilities/:merchant_profile_id/channels/:purchase_channel/reject", manageChannel, rs.rejectChannel)
	router.POST("/admin/merchant/purchase-channel-eligibilities/:merchant_profile_id/channels/:purchase_channel/suspend", manageChannel, rs.suspendChannel)
	router.POST("/admin/merchant/purchase-channel-eligibilities/:merchant_profile_id/channels/:purchase_channel/revoke", manageChannel, rs.revokeChannel)
}
