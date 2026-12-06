package businesspartnerrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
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
		router.POST("/admin/business/partners", managePartner, rs.createPartner)
		router.GET("/admin/business/partners/:id", read, rs.getPartner)
	}

	if obligationUC != nil {
		router.GET("/admin/business/partners/:id/obligations", read, rs.adminListObligations)
		router.GET(
			"/business/partners/:id/obligations",
			auth.RequireAny(permission.ObligationsReadBusinessPartner),
			rs.partnerListObligations,
		)
		router.POST(
			"/business/partners/:id/contracts/:contract_id/installments/:installment_id/pay",
			auth.RequireAny(permission.PaymentsStartBusinessPartner),
			rs.payObligation,
		)
	}

	if membershipUC == nil {
		return
	}

	router.GET("/admin/business/partners/:id/memberships", read, rs.list)
	router.POST("/admin/business/partners/:id/memberships/eligibility", manage, rs.approveEligibility)
	router.POST("/admin/business/partners/:id/memberships", manage, rs.submit)
	router.POST("/admin/business/partners/:id/memberships/transfer-to-organizational", manage, rs.transfer)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/activate", manage, rs.activate)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/suspend", manage, rs.suspend)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/reactivate", manage, rs.reactivate)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/request-termination", manage, rs.requestTermination)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/cancel-termination", manage, rs.cancelTermination)
	router.POST("/admin/business/partners/:id/memberships/:membership_id/terminate", manage, rs.terminate)
}

// list handles GET /api/v1/admin/business/partners/{id}/memberships.
//
//	@Summary		List business partner memberships
//	@Description	Returns the memberships of a business partner. An empty list is a successful empty state. Requires bnpl:businesspartners:read:any.
//	@Tags			Business Partners Admin
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			limit	query	int	false	"Page size, 1 to 1000 (default 100)"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ListSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships [get]
func (rs *resource) list(c *gin.Context) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	limit, ok := limitQuery(c)
	if !ok {
		return
	}

	memberships, err := rs.membershipUC.List(c.Request.Context(), businesspartnermembershipuc.ListInput{
		BusinessPartnerID: partnerID,
		Limit:             limit,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, toListResponse(memberships))
}

// approveEligibility handles POST /api/v1/admin/business/partners/{id}/memberships/eligibility.
//
//	@Summary		Approve membership eligibility
//	@Description	Records an approved eligibility decision for a credit owner before submit or scope transfer. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			request	body	approveEligibilityRequest	true	"Eligibility approval"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	EligibilitySuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/eligibility [post]
func (rs *resource) approveEligibility(c *gin.Context) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req approveEligibilityRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.membershipUC.ApproveEligibility(c.Request.Context(), businesspartnermembershipuc.ApproveEligibilityInput{
		BusinessPartnerID: partnerID,
		CreditOwnerID:     req.CreditOwnerID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toEligibilityResponse(output))
}

// submit handles POST /api/v1/admin/business/partners/{id}/memberships.
//
//	@Summary		Submit a pending membership
//	@Description	Creates a pending membership for a credit owner after an approved eligibility decision. A pending membership blocks purchases and other memberships. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			request	body	submitMembershipRequest	true	"Membership request"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships [post]
func (rs *resource) submit(c *gin.Context) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	var req submitMembershipRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.membershipUC.Submit(c.Request.Context(), businesspartnermembershipuc.SubmitInput{
		BusinessPartnerID:     partnerID,
		CreditOwnerID:         req.CreditOwnerID,
		EligibilityDecisionID: req.EligibilityDecisionID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}

// transfer handles POST /api/v1/admin/business/partners/{id}/memberships/transfer-to-organizational.
//
//	@Summary		Transfer a credit owner to organizational credit scope
//	@Description	Atomically creates an active membership, expires the personal credit accounts, and sets the organizational scope. Open personal obligations (contracts, unpaid installments including future ones, open payment attempts, unreleased checkout claims, or credit exposure) deny the transfer: a denial decision is recorded and 409 is returned. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			request	body	transferRequest	true	"Scope transfer request"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/transfer-to-organizational [post]
func (rs *resource) transfer(c *gin.Context) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req transferRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.membershipUC.Transfer(c.Request.Context(), businesspartnermembershipuc.TransferInput{
		BusinessPartnerID:     partnerID,
		CreditOwnerID:         req.CreditOwnerID,
		EligibilityDecisionID: req.EligibilityDecisionID,
		CommandID:             req.CommandID,
		ActorID:               actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}

// activate handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/activate.
//
//	@Summary		Activate a membership
//	@Description	Moves a pending membership to active after partner, Identity organization and guarantee validation, and sets the organizational credit scope. Open obligations (contracts, unpaid installments including future ones, open payment attempts, unreleased checkout claims, or credit exposure) deny activation: a denial decision is recorded and 409 is returned. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	commandRequest	true	"Command"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/activate [post]
func (rs *resource) activate(c *gin.Context) {
	rs.command(c, rs.membershipUC.Activate)
}

// suspend handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/suspend.
//
//	@Summary		Suspend a membership
//	@Description	Blocks organizational purchases of an active membership and records a restriction decision. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	commandRequest	true	"Command"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/suspend [post]
func (rs *resource) suspend(c *gin.Context) {
	rs.command(c, rs.membershipUC.Suspend)
}

// reactivate handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/reactivate.
//
//	@Summary		Reactivate a suspended membership
//	@Description	Clears the membership suspension only. Collections and other credit usage restrictions stay in force. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	commandRequest	true	"Command"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/reactivate [post]
func (rs *resource) reactivate(c *gin.Context) {
	rs.command(c, rs.membershipUC.Reactivate)
}

// requestTermination handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/request-termination.
//
//	@Summary		Request membership termination
//	@Description	Moves an active or suspended membership to pending_termination; purchases stay blocked. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	commandRequest	true	"Command"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/request-termination [post]
func (rs *resource) requestTermination(c *gin.Context) {
	rs.command(c, rs.membershipUC.RequestTermination)
}

// cancelTermination handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/cancel-termination.
//
//	@Summary		Cancel a termination request
//	@Description	Restores a pending_termination membership to the explicit prior status (active or suspended). Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	cancelTerminationRequest	true	"Cancel termination request"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/cancel-termination [post]
func (rs *resource) cancelTermination(c *gin.Context) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	membershipID, ok := membershipIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req cancelTerminationRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.membershipUC.CancelTermination(c.Request.Context(), businesspartnermembershipuc.CancelTerminationInput{
		MembershipInput: businesspartnermembershipuc.MembershipInput{
			BusinessPartnerID: partnerID,
			MembershipID:      membershipID,
			CommandID:         req.CommandID,
			ActorID:           actor,
		},
		RestoreStatus: req.RestoreStatus,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}

// terminate handles POST /api/v1/admin/business/partners/{id}/memberships/{membership_id}/terminate.
//
//	@Summary		Terminate a membership
//	@Description	Terminates the membership only when the owner has no open obligations (contracts, unpaid installments including future ones, open payment attempts, unreleased checkout claims, or credit exposure). Otherwise a denial decision is recorded and 409 is returned. Expires organizational credit accounts and clears the organizational scope. Requires bnpl:businesspartners:memberships:manage:any.
//	@Tags			Business Partners Admin
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			membership_id	path	string	true	"Membership UUID"	format(uuid)
//	@Param			request	body	commandRequest	true	"Command"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:memberships:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CommandSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/memberships/{membership_id}/terminate [post]
func (rs *resource) terminate(c *gin.Context) {
	rs.command(c, rs.membershipUC.Terminate)
}

// command runs a membership command whose body is only a command id.
func (rs *resource) command(
	c *gin.Context,
	run func(context.Context, businesspartnermembershipuc.MembershipInput) (businesspartnermembershipuc.Output, error),
) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	membershipID, ok := membershipIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req commandRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := run(c.Request.Context(), businesspartnermembershipuc.MembershipInput{
		BusinessPartnerID: partnerID,
		MembershipID:      membershipID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}
