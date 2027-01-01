package checkoutsessionrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

type resource struct {
	checkoutSession *checkoutsessionuc.UseCase
}

// RegisterOptions configures merchant checkout-session route registration.
type RegisterOptions struct{}

// RegisterPartner attaches merchant server-to-server checkout routes to router.
//
// SECURITY BOUNDARY: this registration is separated from RegisterCustomerToken
// because merchant requests authenticate with terminal credentials and carry
// merchant-scoped permissions. The split is about caller trust/authentication,
// NOT internal versus external merchant classification. All merchants use this
// terminal-authenticated surface regardless of their business classification.
// Do not merge the route groups or apply customer-token trust rules here.
//
// router must be the /api/v1/partner group already guarded by
// middleware.PartnerTerminalAuth (terminal credentials only). Merchant identity
// and permissions come from the authenticated terminal principal.
// X-Auth-Subject-Id, X-Auth-Tenant-Id, X-Auth-Context-Id, and
// X-Auth-Permissions are never required and never trusted for Merchant
// identity or permissions on these routes.
func RegisterPartner(
	router *gin.RouterGroup,
	checkoutSession *checkoutsessionuc.UseCase,
	_ RegisterOptions,
) {
	if checkoutSession == nil {
		return
	}

	rs := &resource{checkoutSession: checkoutSession}

	sessions := router.Group("/checkout-sessions")
	sessions.POST(
		"",
		middleware.RequirePartnerTerminalAny(permission.CheckoutSessionsCreateMerchant),
		rs.CreatePartner,
	)
	sessions.GET(
		"/:checkout_session_token",
		middleware.RequirePartnerTerminalAny(permission.CheckoutSessionsReadMerchant),
		rs.GetPartnerStatus,
	)
	sessions.PUT(
		"/:checkout_session_token/credit-kind",
		middleware.RequirePartnerTerminalAny(permission.CheckoutSessionsCreateMerchant),
		rs.SelectCreditKind,
	)
	sessions.POST(
		"/:checkout_session_token/cancel",
		middleware.RequirePartnerTerminalAny(permission.CheckoutSessionsCreateMerchant),
		rs.CancelByMerchant,
	)
	sessions.POST(
		"/:checkout_session_token/verify",
		middleware.RequirePartnerTerminalAny(permission.CheckoutSessionsCreateMerchant),
		rs.VerifyByMerchant,
	)

	returnDestinations := router.Group("/return-destinations")
	returnDestinations.PUT(
		"/:return_destination_name",
		middleware.RequirePartnerTerminalAny(permission.CheckoutReturnDestinationsManageMerchant),
		rs.UpsertReturnDestination,
	)
}

// RegisterCustomerToken attaches the unauthenticated customer checkout routes to
// router as a sibling of the gateway AuthContext.Attach group.
//
// SECURITY BOUNDARY: hosted browser routes must remain separate from the
// terminal-authenticated merchant routes. The public token locates a checkout;
// it does not authenticate a merchant or authorize purchase confirmation.
// Confirmation requires the checkout-bound, single-use OTP. This distinction
// is independent of whether the merchant is internal or external.
//
// router must be the /api/v1 group without AuthContext.Attach. The public
// checkout token is an unguessable locator; OTP verification authorizes
// confirmation. These routes never require JWT tenant/context headers.
func RegisterCustomerToken(
	router *gin.RouterGroup,
	checkoutSession *checkoutsessionuc.UseCase,
	_ RegisterOptions,
) {
	if checkoutSession == nil {
		return
	}

	rs := &resource{checkoutSession: checkoutSession}

	sessions := router.Group("/checkout-sessions")
	sessions.Use(middleware.HostedExternalHardening())
	sessions.GET("/:checkout_session_token", rs.GetHostedExternal)
	sessions.PUT("/:checkout_session_token/selection", rs.SelectSelection)
	sessions.POST("/:checkout_session_token/otp-challenges", rs.RequestHostedExternalOTP)
	sessions.POST("/:checkout_session_token/confirm", rs.ConfirmHostedExternal)
	sessions.GET("/:checkout_session_token/confirmation-status", rs.GetHostedConfirmationStatus)
	sessions.GET("/:checkout_session_token/return", rs.ReturnHostedExternal)
	sessions.POST("/:checkout_session_token/cancel", rs.CancelByToken)
}
