package repaymentbatchrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type RegisterOptions struct {
	ProviderCode string
	ReturnURL    string
}

type resource struct {
	uc           *repaymentbatchuc.UseCase
	checkout     *checkoutsessionuc.UseCase
	providerCode string
	urls         extcollection.ReturnURLs
}

func Register(router *gin.RouterGroup, uc *repaymentbatchuc.UseCase, checkout *checkoutsessionuc.UseCase, opts RegisterOptions) {
	if uc == nil || checkout == nil {
		return
	}

	auth := middleware.AuthContext()
	rs := &resource{uc: uc, checkout: checkout, providerCode: opts.ProviderCode, urls: extcollection.ReturnURLs{
		Success: opts.ReturnURL, Failure: opts.ReturnURL, Cancel: opts.ReturnURL,
	}}
	router.POST("/repayments", auth.RequireAny(permission.PaymentsStartSelf), rs.Create)
	router.GET("/payments/:payment_id", auth.RequireAny(permission.PaymentsReadSelf), rs.Get)
	router.POST("/payments/:payment_id/retry", auth.RequireAny(permission.PaymentsStartSelf), rs.Retry)
}
