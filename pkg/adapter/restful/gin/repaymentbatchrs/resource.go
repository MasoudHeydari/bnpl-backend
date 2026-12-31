package repaymentbatchrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type RegisterOptions struct {
	ProviderCode string
	ReturnURL    string
}

type resource struct {
	uc           *repaymentbatchuc.UseCase
	providerCode string
	urls         extcollection.ReturnURLs
}

func Register(router *gin.RouterGroup, uc *repaymentbatchuc.UseCase, opts RegisterOptions) {
	if uc == nil {
		return
	}

	auth := middleware.AuthContext()
	rs := &resource{uc: uc, providerCode: opts.ProviderCode, urls: extcollection.ReturnURLs{
		Success: opts.ReturnURL, Failure: opts.ReturnURL, Cancel: opts.ReturnURL,
	}}
	router.POST("/repayment-batches", auth.RequireAny(permission.PaymentsStartSelf), rs.Create)
	router.GET("/repayment-batches/:batch_id", auth.RequireAny(permission.PaymentsReadSelf), rs.Get)
	router.POST("/repayment-batches/:batch_id/start", auth.RequireAny(permission.PaymentsStartSelf), rs.Start)
	router.POST("/repayment-batches/:batch_id/retry", auth.RequireAny(permission.PaymentsStartSelf), rs.Retry)
	router.POST("/repayment-batches/:batch_id/release", auth.RequireAny(permission.PaymentsStartSelf), rs.Release)
}
