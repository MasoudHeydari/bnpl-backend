package merchantcommercialtermsrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
)

const proposalRoute = "/admin/policy/merchant-commercial-terms/merchants/:merchant_profile_id/proposals"

type commands interface {
	Propose(context.Context, merchantcommercialtermsuc.ProposeInput) (merchantcommercialtermsuc.Output, error)
	Review(context.Context, merchantcommercialtermsuc.ReviewInput) (merchantcommercialtermsuc.Output, error)
}

type resource struct {
	uc commands
}

// Register mounts both independent privileges on the gateway-authenticated API group.
func Register(router *gin.RouterGroup, uc *merchantcommercialtermsuc.UseCase) {
	if uc == nil {
		return
	}

	register(router, &resource{uc: uc})
}

func register(router *gin.RouterGroup, rs *resource) {
	auth := middleware.AuthContext()
	router.POST(proposalRoute, auth.RequireAny(permission.MerchantCommercialTermsProposeAny), rs.propose)
	router.POST(proposalRoute+"/:proposal_id/review", auth.RequireAny(permission.MerchantCommercialTermsReviewAny), rs.review)
}
