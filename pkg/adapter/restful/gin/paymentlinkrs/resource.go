package paymentlinkrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type paymentLinks interface {
	TrustedClientKey(clientAddress, proxyProof string) string
	ResolvePublic(context.Context, merchantpaymentlinkuc.ResolvePublicInput) (merchantpaymentlinkuc.ResolvePublicOutput, error)
	LoadUsableByPublicToken(context.Context, string) (model.MerchantPaymentLink, error)
	LoadHistoricalByPublicToken(context.Context, string) (model.MerchantPaymentLink, error)
}

type paymentLinkCheckout interface {
	CreateFromPaymentLink(context.Context, checkoutsessionuc.CreateFromPaymentLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error)
	ExternalCustomerIDForSubject(context.Context, model.ExternalSubjectID) (model.ExternalCustomerID, error)
	GetPaymentLinkSession(context.Context, checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	SelectPaymentLinkSelection(context.Context, checkoutsessionuc.SelectPaymentLinkSelectionInput) (checkoutsessionuc.SelectSelectionOutput, error)
	ConfirmPaymentLink(context.Context, checkoutsessionuc.ConfirmPaymentLinkInput) (checkoutsessionuc.ConfirmOutput, error)
	CancelPaymentLinkSession(context.Context, checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.CancelOutput, error)
}

type resource struct {
	paymentLink       paymentLinks
	checkoutSession   paymentLinkCheckout
	pointCheckout     PointBuyerCheckout
	resolvePointAware func(context.Context, merchantpaymentlinkuc.ResolvePublicInput) (merchantpaymentlinkuc.ResolvePublicOutput, error)
}

// RegisterOptions configures payment-link customer route registration.
type RegisterOptions struct {
	PointCheckout     PointBuyerCheckout
	ResolvePointAware func(context.Context, merchantpaymentlinkuc.ResolvePublicInput) (merchantpaymentlinkuc.ResolvePublicOutput, error)
}

// RegisterPublic attaches the unauthenticated payment-link resolve route.
//
// router must be the /api/v1 group without AuthContext.Attach.
func RegisterPublic(
	router *gin.RouterGroup,
	paymentLink *merchantpaymentlinkuc.UseCase,
	opts RegisterOptions,
) {
	if paymentLink == nil {
		return
	}

	resolve := opts.ResolvePointAware
	if resolve == nil {
		resolve = paymentLink.ResolvePublic
	}

	rs := &resource{paymentLink: paymentLink, resolvePointAware: resolve}
	links := router.Group("/payment-links", middleware.PaymentLinkHardening())
	links.GET("/:payment_link_token", rs.ResolvePublic)
}

// RegisterCustomer attaches authenticated payment-link checkout routes.
//
// router must be a /api/v1 group already guarded by middleware.AuthContext.Attach.
func RegisterCustomer(
	router *gin.RouterGroup,
	paymentLink *merchantpaymentlinkuc.UseCase,
	checkoutSession *checkoutsessionuc.UseCase,
	opts RegisterOptions,
) {
	if paymentLink == nil || checkoutSession == nil {
		return
	}

	rs := &resource{
		paymentLink:     paymentLink,
		checkoutSession: checkoutSession,
		pointCheckout:   opts.PointCheckout,
	}
	authMW := middleware.AuthContext()
	requireRead := authMW.RequireAny(permission.CheckoutSessionsReadSelf)
	requireStart := authMW.RequireAny(permission.CheckoutSessionsStartSelf)

	links := router.Group("/payment-links", middleware.PaymentLinkHardening())
	links.POST(
		"/:payment_link_token/checkout-sessions",
		requireStart,
		rs.CreateCheckoutSession,
	)
	links.GET(
		"/:payment_link_token/checkout-sessions/:checkout_session_token",
		requireRead,
		rs.GetCheckoutSession,
	)
	links.PUT(
		"/:payment_link_token/checkout-sessions/:checkout_session_token/selection",
		requireStart,
		rs.SelectSelection,
	)
	links.POST(
		"/:payment_link_token/checkout-sessions/:checkout_session_token/confirm",
		requireStart,
		rs.Confirm,
	)

	links.POST("/:payment_link_token/checkout-sessions/:checkout_session_token/cancel", requireStart, rs.Cancel)

	// The hosted return URL carries the session token, not the link token.
	// These routes reuse the same JWT, ownership, and payment_link channel gates.
	links.GET("/checkout-sessions/:checkout_session_token", requireRead, rs.GetContinuation)
	links.PUT("/checkout-sessions/:checkout_session_token/selection", requireStart, rs.SelectContinuation)
	links.POST("/checkout-sessions/:checkout_session_token/confirm", requireStart, rs.ConfirmContinuation)
	links.POST("/checkout-sessions/:checkout_session_token/cancel", requireStart, rs.CancelContinuation)
}
