package installmentpaymentrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type resource struct {
	uc           *repaymentbatchuc.UseCase
	providerCode string
	urls         extcollection.ReturnURLs
}

// RegisterOptions configures installment payment route registration.
type RegisterOptions struct {
	ProviderCode string
	ReturnURL    string
}

// Register attaches installment payment routes to the API RouterGroup provided
// by wiring (typically /api/v1). Passing *gin.RouterGroup keeps this resource
// from mounting directly on the root Engine.
func Register(
	router *gin.RouterGroup,
	uc *repaymentbatchuc.UseCase,
	opts RegisterOptions,
) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc, providerCode: opts.ProviderCode, urls: extcollection.ReturnURLs{Success: opts.ReturnURL, Failure: opts.ReturnURL, Cancel: opts.ReturnURL}}
	authMW := middleware.AuthContext()
	router.POST(
		"/contracts/:contract_id/installments/:installment_id/pay",
		authMW.RequireAny(permission.PaymentsStartSelf),
		rs.PaySingle,
	)
}
