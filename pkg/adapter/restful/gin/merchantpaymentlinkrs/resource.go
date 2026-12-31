package merchantpaymentlinkrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type resource struct {
	paymentLink    *merchantpaymentlinkuc.UseCase
	issuePointLink func(context.Context, merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error)
}

// RegisterOptions configures merchant payment-link route registration.
type RegisterOptions struct {
	// IssuePointLink is the separately wired outlet-free publication path.
	// An absent callback never falls back to writing an Outlet-based link.
	IssuePointLink func(context.Context, merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error)
}

// RegisterMerchant attaches merchant payment-link lifecycle routes to router.
//
// router must be a /api/v1 group already guarded by middleware.AuthContext.Attach.
func RegisterMerchant(
	router *gin.RouterGroup,
	paymentLink *merchantpaymentlinkuc.UseCase,
	opts RegisterOptions,
) {
	if paymentLink == nil {
		return
	}

	rs := &resource{paymentLink: paymentLink, issuePointLink: opts.IssuePointLink}
	authMW := middleware.AuthContext()
	requireRead := authMW.RequireAny(permission.MerchantPaymentLinksReadMerchant)
	requireManage := authMW.RequireAny(permission.MerchantPaymentLinksManageMerchant)
	workspace := authMW.RequireMerchantWorkspace()

	router.GET(
		"/merchant/payment-links",
		requireRead,
		workspace,
		rs.List,
	)
	router.POST(
		"/merchant/payment-links",
		requireManage,
		workspace,
		rs.Create,
	)
	router.GET(
		"/merchant/payment-links/:payment_link_id",
		requireRead,
		workspace,
		rs.Get,
	)
	router.POST(
		"/merchant/payment-links/:payment_link_id/rotate",
		requireManage,
		workspace,
		rs.Rotate,
	)
	router.POST(
		"/merchant/payment-links/:payment_link_id/revoke",
		requireManage,
		workspace,
		rs.Revoke,
	)
	router.GET(
		"/merchant/payment-links/:payment_link_id/history",
		requireRead,
		workspace,
		rs.History,
	)
}
