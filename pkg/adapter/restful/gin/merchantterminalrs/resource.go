package merchantterminalrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantterminaluc"
)

type resource struct {
	merchantTerminal *merchantterminaluc.UseCase
}

// RegisterOptions configures merchant terminal route registration.
type RegisterOptions struct{}

// RegisterMerchant attaches merchant outlet terminal lifecycle routes to router.
//
// router must be a /api/v1 group already guarded by
// middleware.AuthContext.Attach. Merchant identity and outlet scope are
// resolved by the Gateway; the human subject is not the merchant identity.
// These routes manage the partner terminal and API keys of one outlet. They are
// outlet-scoped: ALL_OUTLETS and SELECTED_OUTLETS grants both qualify, provided
// the path outlet_id is inside the granted scope (enforced by the handlers).
// They do not accept a path external_merchant_id or partner API-key headers.
func RegisterMerchant(
	router *gin.RouterGroup,
	merchantTerminal *merchantterminaluc.UseCase,
	_ RegisterOptions,
) {
	if merchantTerminal == nil {
		return
	}

	rs := &resource{merchantTerminal: merchantTerminal}
	authMW := middleware.AuthContext()
	requireRead := authMW.RequireAny(permission.MerchantTerminalsReadMerchant)
	requireManage := authMW.RequireAny(permission.MerchantTerminalsManageMerchant)
	workspace := authMW.RequireMerchantWorkspace()

	router.GET(
		"/merchant/outlets/:external_outlet_id/terminal",
		requireRead,
		workspace,
		rs.Get,
	)
	router.POST(
		"/merchant/outlets/:external_outlet_id/terminal",
		requireManage,
		workspace,
		rs.Provision,
	)
	router.POST(
		"/merchant/outlets/:external_outlet_id/terminal/credentials/rotate",
		requireManage,
		workspace,
		rs.Rotate,
	)
	router.POST(
		"/merchant/outlets/:external_outlet_id/terminal/credentials/:credential_id/retire",
		requireManage,
		workspace,
		rs.Retire,
	)
}
