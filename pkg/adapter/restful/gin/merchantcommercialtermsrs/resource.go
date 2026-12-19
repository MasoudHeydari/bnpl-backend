package merchantcommercialtermsrs

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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

// propose records a pending commercial terms command.
//
//	@Summary		Propose merchant commercial terms
//	@Description	Requires bnpl:merchantcommercialterms:propose:any. A pending proposal changes no effective terms.
//	@Tags			Merchant Commercial Terms
//	@Accept			json
//	@Produce		json
//	@Security		PermissionAuth
//	@Param			x-auth-subject-id	header	string	true	"Trusted administrator subject from Identity"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Trusted tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Trusted authorization context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Gateway permissions"	example(bnpl:merchantcommercialterms:propose:any)
//	@Param			merchant_profile_id	path	string	true	"Internal BNPL merchant profile UUID"	format(uuid)
//	@Param			X-Trace-Id	header	string	false	"Optional request trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Param			request	body	proposeRequest	true	"Commercial terms proposal"
//	@Success		201	{object}	SuccessSchema	"Proposal recorded"
//	@Success		200	{object}	SuccessSchema	"Exact replay"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		413	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header			201	{string}	X-Trace-Id	"Always returned"
//	@Header			201	{string}	X-Request-Id	"Always returned"
//	@Header			201	{string}	X-Correlation-Id	"Always returned"
//	@Header			200	{string}	X-Trace-Id	"Always returned"
//	@Header			200	{string}	X-Request-Id	"Always returned"
//	@Header			200	{string}	X-Correlation-Id	"Always returned"
//	@Header			400	{string}	X-Trace-Id	"Always returned"
//	@Header			400	{string}	X-Request-Id	"Always returned"
//	@Header			400	{string}	X-Correlation-Id	"Always returned"
//	@Header			401	{string}	X-Trace-Id	"Always returned"
//	@Header			401	{string}	X-Request-Id	"Always returned"
//	@Header			401	{string}	X-Correlation-Id	"Always returned"
//	@Header			403	{string}	X-Trace-Id	"Always returned"
//	@Header			403	{string}	X-Request-Id	"Always returned"
//	@Header			403	{string}	X-Correlation-Id	"Always returned"
//	@Header			404	{string}	X-Trace-Id	"Always returned"
//	@Header			404	{string}	X-Request-Id	"Always returned"
//	@Header			404	{string}	X-Correlation-Id	"Always returned"
//	@Header			409	{string}	X-Trace-Id	"Always returned"
//	@Header			409	{string}	X-Request-Id	"Always returned"
//	@Header			409	{string}	X-Correlation-Id	"Always returned"
//	@Header			413	{string}	X-Trace-Id	"Always returned"
//	@Header			413	{string}	X-Request-Id	"Always returned"
//	@Header			413	{string}	X-Correlation-Id	"Always returned"
//	@Header			422	{string}	X-Trace-Id	"Always returned"
//	@Header			422	{string}	X-Request-Id	"Always returned"
//	@Header			422	{string}	X-Correlation-Id	"Always returned"
//	@Header			500	{string}	X-Trace-Id	"Always returned"
//	@Header			500	{string}	X-Request-Id	"Always returned"
//	@Header			500	{string}	X-Correlation-Id	"Always returned"
//	@Router			/api/v1/admin/policy/merchant-commercial-terms/merchants/{merchant_profile_id}/proposals [post]
func (rs *resource) propose(c *gin.Context) {
	auth, ok := trustedAuth(c)
	if !ok {
		return
	}

	id, ok := merchantProfileParam(c)
	if !ok {
		return
	}

	var request proposeRequest
	if !bind(c, &request) {
		return
	}

	result, err := rs.uc.Propose(c.Request.Context(), merchantcommercialtermsuc.ProposeInput{
		Auth:                   auth,
		CommandID:              request.CommandID,
		MerchantProfileID:      id,
		AgreementID:            request.AgreementID,
		FinancingPlanVersionID: request.FinancingPlanVersionID,
		Channel:                request.Channel,
		Terms:                  *request.Terms,
		Reason:                 request.Reason,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantCommercialTermsProposed,
		serdser.SuccessMessageMerchantCommercialTermsProposed,
		toResponse(result),
	)
}

// review records an independent approval or rejection.
//
//	@Summary		Review merchant commercial terms
//	@Description	Requires bnpl:merchantcommercialterms:review:any and a different operator in the proposal's tenant and context.
//	@Tags			Merchant Commercial Terms
//	@Accept			json
//	@Produce		json
//	@Security		PermissionAuth
//	@Param			x-auth-subject-id	header	string	true	"Trusted reviewer subject from Identity"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Trusted tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Trusted authorization context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Gateway permissions"	example(bnpl:merchantcommercialterms:review:any)
//	@Param			merchant_profile_id	path	string	true	"Internal BNPL merchant profile UUID"	format(uuid)
//	@Param			proposal_id	path	string	true	"Internal commercial terms proposal UUID"	format(uuid)
//	@Param			X-Trace-Id	header	string	false	"Optional request trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Param			request	body	reviewRequest	true	"Approval or rejection"
//	@Success		200	{object}	SuccessSchema	"Decision recorded or exact replay returned"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		413	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header			200	{string}	X-Trace-Id	"Always returned"
//	@Header			200	{string}	X-Request-Id	"Always returned"
//	@Header			200	{string}	X-Correlation-Id	"Always returned"
//	@Header			400	{string}	X-Trace-Id	"Always returned"
//	@Header			400	{string}	X-Request-Id	"Always returned"
//	@Header			400	{string}	X-Correlation-Id	"Always returned"
//	@Header			401	{string}	X-Trace-Id	"Always returned"
//	@Header			401	{string}	X-Request-Id	"Always returned"
//	@Header			401	{string}	X-Correlation-Id	"Always returned"
//	@Header			403	{string}	X-Trace-Id	"Always returned"
//	@Header			403	{string}	X-Request-Id	"Always returned"
//	@Header			403	{string}	X-Correlation-Id	"Always returned"
//	@Header			404	{string}	X-Trace-Id	"Always returned"
//	@Header			404	{string}	X-Request-Id	"Always returned"
//	@Header			404	{string}	X-Correlation-Id	"Always returned"
//	@Header			409	{string}	X-Trace-Id	"Always returned"
//	@Header			409	{string}	X-Request-Id	"Always returned"
//	@Header			409	{string}	X-Correlation-Id	"Always returned"
//	@Header			413	{string}	X-Trace-Id	"Always returned"
//	@Header			413	{string}	X-Request-Id	"Always returned"
//	@Header			413	{string}	X-Correlation-Id	"Always returned"
//	@Header			422	{string}	X-Trace-Id	"Always returned"
//	@Header			422	{string}	X-Request-Id	"Always returned"
//	@Header			422	{string}	X-Correlation-Id	"Always returned"
//	@Header			500	{string}	X-Trace-Id	"Always returned"
//	@Header			500	{string}	X-Request-Id	"Always returned"
//	@Header			500	{string}	X-Correlation-Id	"Always returned"
//	@Router			/api/v1/admin/policy/merchant-commercial-terms/merchants/{merchant_profile_id}/proposals/{proposal_id}/review [post]
func (rs *resource) review(c *gin.Context) {
	const op = "merchantcommercialtermsrs.resource.review"

	auth, ok := trustedAuth(c)
	if !ok {
		return
	}

	id, ok := merchantProfileParam(c)
	if !ok {
		return
	}

	proposalID, err := model.ParseDecisionID(c.Param("proposal_id"))
	if err != nil || proposalID.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: valid internal proposal id is required", op)))
		return
	}

	var request reviewRequest
	if !bind(c, &request) {
		return
	}

	result, err := rs.uc.Review(c.Request.Context(), merchantcommercialtermsuc.ReviewInput{
		Auth:              auth,
		CommandID:         request.CommandID,
		MerchantProfileID: id,
		ProposalID:        proposalID,
		Approve:           *request.Approve,
		Reason:            request.Reason,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantCommercialTermsReviewed,
		serdser.SuccessMessageMerchantCommercialTermsReviewed,
		toResponse(result),
	)
}

func merchantProfileParam(c *gin.Context) (model.MerchantProfileID, bool) {
	const op = "merchantcommercialtermsrs.merchantProfileParam"

	id, err := model.ParseMerchantProfileID(c.Param("merchant_profile_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: valid internal merchant profile id is required", op)))

		return model.MerchantProfileID{}, false
	}

	return id, true
}

func trustedAuth(c *gin.Context) (permission.AuthContext, bool) {
	const op = "merchantcommercialtermsrs.trustedAuth"

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() || auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: trusted authentication context is required", op)))

		return permission.AuthContext{}, false
	}

	return auth, true
}
