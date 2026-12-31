package businesspartnerrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

type resource struct {
	membershipUC *businesspartnermembershipuc.UseCase
	partnerUC    *businesspartneruc.UseCase
	obligationUC *businesspartnerobligationuc.UseCase
}

// Register attaches business partner routes: administrative partner,
// membership, and obligation routes, plus the partner panel obligation and
// repayment routes. It mounts only on the gateway-authenticated API group;
// actor identities always come from the trusted authentication context, never
// from request bodies. A nil use case skips its routes.
func Register(
	router *gin.RouterGroup,
	membershipUC *businesspartnermembershipuc.UseCase,
	partnerUC *businesspartneruc.UseCase,
	obligationUC *businesspartnerobligationuc.UseCase,
) {
	if membershipUC == nil && partnerUC == nil && obligationUC == nil {
		return
	}

	rs := &resource{
		membershipUC: membershipUC,
		partnerUC:    partnerUC,
		obligationUC: obligationUC,
	}

	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.BusinessPartnersReadAny)
	manage := auth.RequireAny(permission.BusinessPartnerMembershipsManageAny)
	managePartner := auth.RequireAny(permission.BusinessPartnersManageAny)

	if partnerUC != nil {
		router.POST("/admin/business-partners", managePartner, rs.createPartner)
		router.GET("/admin/business-partners/:business_partner_id", read, rs.getPartner)
	}

	if obligationUC != nil {
		router.GET("/admin/business-partners/:business_partner_id/obligations", read, rs.adminListObligations)
		router.GET(
			"/business-partners/:business_partner_id/obligations",
			auth.RequireAny(permission.ObligationsReadBusinessPartner),
			rs.partnerListObligations,
		)
		router.POST(
			"/business-partners/:business_partner_id/contracts/:contract_id/installments/:installment_id/pay",
			auth.RequireAny(permission.PaymentsStartBusinessPartner),
			rs.payObligation,
		)
	}

	if membershipUC == nil {
		return
	}

	router.GET("/admin/business-partners/:business_partner_id/memberships", read, rs.list)
	router.POST("/admin/business-partners/:business_partner_id/memberships/eligibility", manage, rs.approveEligibility)
	router.POST("/admin/business-partners/:business_partner_id/memberships", manage, rs.submit)
	router.POST("/admin/business-partners/:business_partner_id/memberships/transfer-to-organizational-credit", manage, rs.transfer)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/activate", manage, rs.activate)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/suspend", manage, rs.suspend)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/reactivate", manage, rs.reactivate)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/request-termination", manage, rs.requestTermination)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/cancel-termination", manage, rs.cancelTermination)
	router.POST("/admin/business-partners/:business_partner_id/memberships/:membership_id/terminate", manage, rs.terminate)
}
