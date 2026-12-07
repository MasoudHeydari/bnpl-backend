package paymentlinkrs

import (
	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type resource struct {
	paymentLink     *merchantpaymentlinkuc.UseCase
	checkoutSession *checkoutsessionuc.UseCase
}

// RegisterOptions configures payment-link customer route registration.
type RegisterOptions struct{}

// RegisterPublic attaches the unauthenticated payment-link resolve route.
//
// router must be the /api/v1 group without AuthContext.Attach.
func RegisterPublic(
	router *gin.RouterGroup,
	paymentLink *merchantpaymentlinkuc.UseCase,
	_ RegisterOptions,
) {
	if paymentLink == nil {
		return
	}

	rs := &resource{paymentLink: paymentLink}
	links := router.Group("/payment/links", middleware.PaymentLinkHardening())
	links.GET("/:token", rs.ResolvePublic)
}

// RegisterCustomer attaches authenticated payment-link checkout routes.
//
// router must be a /api/v1 group already guarded by middleware.AuthContext.Attach.
func RegisterCustomer(
	router *gin.RouterGroup,
	paymentLink *merchantpaymentlinkuc.UseCase,
	checkoutSession *checkoutsessionuc.UseCase,
	_ RegisterOptions,
) {
	if paymentLink == nil || checkoutSession == nil {
		return
	}

	rs := &resource{
		paymentLink:     paymentLink,
		checkoutSession: checkoutSession,
	}
	authMW := middleware.AuthContext()
	requireRead := authMW.RequireAny(permission.CheckoutSessionsReadSelf)
	requireStart := authMW.RequireAny(permission.CheckoutSessionsStartSelf)

	links := router.Group("/payment/links", middleware.PaymentLinkHardening())
	links.POST(
		"/:token/checkout/sessions",
		requireStart,
		rs.CreateCheckoutSession,
	)
	links.GET(
		"/:token/checkout/sessions/:session_token",
		requireRead,
		rs.GetCheckoutSession,
	)
	links.PUT(
		"/:token/checkout/sessions/:session_token/selection",
		requireStart,
		rs.SelectSelection,
	)
	links.POST(
		"/:token/checkout/sessions/:session_token/confirm",
		requireStart,
		rs.Confirm,
	)
}
