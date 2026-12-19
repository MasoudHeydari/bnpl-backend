package merchanteligibilityrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

type resource struct {
	uc *merchanteligibilityuc.UseCase
}

// Register attaches the merchant and administrator eligibility routes. It
// mounts only on the gateway-authenticated API group. A nil use case registers
// nothing.
func Register(router *gin.RouterGroup, uc *merchanteligibilityuc.UseCase) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc}

	auth := middleware.AuthContext()
	workspace := auth.RequireMerchantWorkspace()
	merchantWide := auth.RequireAllMerchantOutlets()
	readFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesReadMerchant)
	requestFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesRequestMerchant)
	readChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesReadMerchant)
	requestChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesRequestMerchant)
	manageFinancing := auth.RequireAny(permission.MerchantFinancingEligibilitiesManageAny)
	manageChannel := auth.RequireAny(permission.MerchantPurchaseChannelEligibilitiesManageAny)

	router.GET("/merchant/financingeligibilities", readFinancing, workspace, rs.listCatalog)
	router.POST("/merchant/financingeligibilities", requestFinancing, workspace, merchantWide, rs.requestFinancing)
	router.GET("/merchant/purchasechanneleligibilities", readChannel, workspace, rs.listChannels)
	router.POST("/merchant/purchasechanneleligibilities", requestChannel, workspace, merchantWide, rs.requestChannel)

	router.POST("/admin/merchant/financingeligibilities/:merchant_profile_id/plans/:plan_id/approve", manageFinancing, rs.approveFinancing)
	router.POST("/admin/merchant/financingeligibilities/:merchant_profile_id/plans/:plan_id/reject", manageFinancing, rs.rejectFinancing)
	router.POST("/admin/merchant/financingeligibilities/:merchant_profile_id/plans/:plan_id/suspend", manageFinancing, rs.suspendFinancing)
	router.POST("/admin/merchant/financingeligibilities/:merchant_profile_id/plans/:plan_id/revoke", manageFinancing, rs.revokeFinancing)
	router.POST("/admin/merchant/purchasechanneleligibilities/:merchant_profile_id/channels/:channel/approve", manageChannel, rs.approveChannel)
	router.POST("/admin/merchant/purchasechanneleligibilities/:merchant_profile_id/channels/:channel/reject", manageChannel, rs.rejectChannel)
	router.POST("/admin/merchant/purchasechanneleligibilities/:merchant_profile_id/channels/:channel/suspend", manageChannel, rs.suspendChannel)
	router.POST("/admin/merchant/purchasechanneleligibilities/:merchant_profile_id/channels/:channel/revoke", manageChannel, rs.revokeChannel)
}

// listCatalog handles GET /api/v1/merchant/financingeligibilities.
//
//	@Summary		List the financing catalog with my eligibilities
//	@Description	Returns active published financing plans with separate visibility, application, exact-version approval, and local readiness.
//	@Description	Catalog flags configure visibility and requestability; the seeded monthly plan is visible but not requestable.
//	@Description	A merchant without a BNPL profile sees visible plans without eligibilities. An empty catalog is HTTP 200, not 404.
//	@Description	Requires bnpl:merchant:financingeligibilities:read:merchant.
//	@Tags			Merchant Eligibilities
//	@Produce		json
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:read:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	CatalogSuccessSchema	"Financing catalog returned"
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/financingeligibilities [get]
func (rs *resource) listCatalog(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	entries, err := rs.uc.ListCatalog(c.Request.Context(), merchanteligibilityuc.ListCatalogInput{Auth: auth})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, toCatalogResponse(entries))
}

// requestFinancing handles POST /api/v1/merchant/financingeligibilities.
//
//	@Summary		Request financing plan eligibility
//	@Description	Requests the exact version reviewed by the authenticated merchant. An exact command replay returns the original response, even after version changes.
//	@Description	Requires bnpl:merchant:financingeligibilities:request:merchant.
//	@Tags			Merchant Eligibilities
//	@Accept			json
//	@Produce		json
//	@Param			request	body	requestFinancingRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:request:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	FinancingSuccessSchema	"Eligibility requested"
//	@Success		200	{object}	FinancingSuccessSchema	"Request replayed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		201	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Router			/api/v1/merchant/financingeligibilities [post]
func (rs *resource) requestFinancing(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	var req requestFinancingRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.RequestFinancing(c.Request.Context(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      auth,
		PlanCode:  req.PlanCode,
		VersionID: req.VersionID,
		CommandID: req.CommandID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRequest(c, output.Replayed, toFinancingResponse(output.Eligibility, output.Replayed))
}

// listChannels handles GET /api/v1/merchant/purchasechanneleligibilities.
//
//	@Summary		List my purchase channel eligibilities
//	@Description	Returns the purchase channel eligibilities of the authenticated merchant. A merchant without a BNPL profile or eligibilities gets an empty list (HTTP 200, not 404).
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:read:merchant.
//	@Tags			Merchant Eligibilities
//	@Produce		json
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:read:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ChannelListSuccessSchema	"Channel eligibilities returned"
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/purchasechanneleligibilities [get]
func (rs *resource) listChannels(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	entries, err := rs.uc.ListChannelCatalog(c.Request.Context(), merchanteligibilityuc.ListChannelsInput{Auth: auth})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, toChannelCatalogResponses(entries))
}

// requestChannel handles POST /api/v1/merchant/purchasechanneleligibilities.
//
//	@Summary		Request purchase channel eligibility
//	@Description	Requests eligibility of the authenticated merchant for a purchase channel. Repeating a request while it is requested or approved returns the stored eligibility with replayed=true.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:request:merchant.
//	@Tags			Merchant Eligibilities
//	@Accept			json
//	@Produce		json
//	@Param			request	body	requestChannelRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:request:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	ChannelSuccessSchema	"Eligibility requested"
//	@Success		200	{object}	ChannelSuccessSchema	"Request replayed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		201	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Router			/api/v1/merchant/purchasechanneleligibilities [post]
func (rs *resource) requestChannel(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	var req requestChannelRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	output, err := rs.uc.RequestChannel(c.Request.Context(), merchanteligibilityuc.RequestChannelInput{
		Auth:      auth,
		Channel:   req.Channel,
		CommandID: commandID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRequest(c, output.Replayed, toChannelOutputResponse(output.Eligibility, output.Replayed))
}

// approveFinancing handles POST /api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/approve.
//
//	@Summary		Approve a financing eligibility
//	@Description	Records exact-version approval for a requested or suspended eligibility. Staff can explicitly provision an active visible plan with merchant self-service disabled.
//	@Description	Each action stores immutable version evidence; exact command replay preserves the original response.
//	@Description	Requires bnpl:merchant:financingeligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			request	body	decideFinancingRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	FinancingDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/approve [post]
func (rs *resource) approveFinancing(c *gin.Context) {
	rs.decideFinancing(c, merchanteligibilityuc.ApproveAction)
}

// rejectFinancing handles POST /api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/reject.
//
//	@Summary		Reject a financing eligibility
//	@Description	Rejects a requested eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:financingeligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			request	body	decideFinancingRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	FinancingDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/reject [post]
func (rs *resource) rejectFinancing(c *gin.Context) {
	rs.decideFinancing(c, merchanteligibilityuc.RejectAction)
}

// suspendFinancing handles POST /api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/suspend.
//
//	@Summary		Suspend a financing eligibility
//	@Description	Suspends an approved eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:financingeligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			request	body	decideFinancingRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	FinancingDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/suspend [post]
func (rs *resource) suspendFinancing(c *gin.Context) {
	rs.decideFinancing(c, merchanteligibilityuc.SuspendAction)
}

// revokeFinancing handles POST /api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/revoke.
//
//	@Summary		Revoke a financing eligibility
//	@Description	Revokes an approved or suspended eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:financingeligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			request	body	decideFinancingRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:financingeligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	FinancingDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/financingeligibilities/{merchant_profile_id}/plans/{plan_id}/revoke [post]
func (rs *resource) revokeFinancing(c *gin.Context) {
	rs.decideFinancing(c, merchanteligibilityuc.RevokeAction)
}

// approveChannel handles POST /api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/approve.
//
//	@Summary		Approve a purchase channel eligibility
//	@Description	Records exact-version approval for a requested or suspended eligibility. Staff can explicitly provision an active visible plan with merchant self-service disabled.
//	@Description	Each action stores immutable version evidence; exact command replay preserves the original response.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			channel	path	string	true	"Purchase channel"	Enums(pos,online,payment_link)
//	@Param			request	body	decideRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ChannelDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/approve [post]
func (rs *resource) approveChannel(c *gin.Context) {
	rs.decideChannel(c, merchanteligibilityuc.ApproveAction)
}

// rejectChannel handles POST /api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/reject.
//
//	@Summary		Reject a purchase channel eligibility
//	@Description	Rejects a requested eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			channel	path	string	true	"Purchase channel"	Enums(pos,online,payment_link)
//	@Param			request	body	decideRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ChannelDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/reject [post]
func (rs *resource) rejectChannel(c *gin.Context) {
	rs.decideChannel(c, merchanteligibilityuc.RejectAction)
}

// suspendChannel handles POST /api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/suspend.
//
//	@Summary		Suspend a purchase channel eligibility
//	@Description	Suspends an approved eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			channel	path	string	true	"Purchase channel"	Enums(pos,online,payment_link)
//	@Param			request	body	decideRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ChannelDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/suspend [post]
func (rs *resource) suspendChannel(c *gin.Context) {
	rs.decideChannel(c, merchanteligibilityuc.SuspendAction)
}

// revokeChannel handles POST /api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/revoke.
//
//	@Summary		Revoke a purchase channel eligibility
//	@Description	Revokes an approved or suspended eligibility. Records an immutable Decision. The command_id makes the decision idempotent.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:manage:any.
//	@Tags			Merchant Eligibilities Admin
//	@Accept			json
//	@Produce		json
//	@Param			merchant_profile_id	path	string	true	"BNPL merchant profile UUID"	format(uuid)
//	@Param			channel	path	string	true	"Purchase channel"	Enums(pos,online,payment_link)
//	@Param			request	body	decideRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ChannelDecisionSuccessSchema	"Decision recorded"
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
//	@Router			/api/v1/admin/merchant/purchasechanneleligibilities/{merchant_profile_id}/channels/{channel}/revoke [post]
func (rs *resource) revokeChannel(c *gin.Context) {
	rs.decideChannel(c, merchanteligibilityuc.RevokeAction)
}

// decideFinancing applies an administrator action to a financing eligibility.
func (rs *resource) decideFinancing(c *gin.Context, action merchanteligibilityuc.Action) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return
	}

	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	var req decideFinancingRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.DecideFinancing(c.Request.Context(), merchanteligibilityuc.DecideFinancingInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		FinancingPlanID:   planID,
		VersionID:         req.VersionID,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toFinancingDecisionResponse(output))
}

// decideChannel applies an administrator action to a channel eligibility.
func (rs *resource) decideChannel(c *gin.Context, action merchanteligibilityuc.Action) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return
	}

	channel, ok := channelParam(c)
	if !ok {
		return
	}

	var req decideRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.DecideChannel(c.Request.Context(), merchanteligibilityuc.DecideChannelInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		Channel:           channel,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toChannelDecisionResponse(output))
}
