package merchantcommercialtermsrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
)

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
