package merchantparticipationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// submit handles POST /api/v1/merchant/participations.
//
//	@Summary		Submit a participation request
//	@Description	Submits a BNPL participation request for the merchant selected by the trusted Gateway workspace.
//	@Description	The authenticated subject is the submitting actor. No client merchant ID is accepted.
//	@Description	The request names the financing plans, purchase channels, and outlets the merchant wants to sell through. The command_id makes the submission idempotent: replaying it returns the stored request with HTTP 200 and replayed=true.
//	@Description	Approval of a request never activates credit sales.
//	@Description	Requires bnpl:merchant:participations:submit:merchant.
//	@Tags			Merchant Participations
//	@Accept			json
//	@Produce		json
//	@Param			request	body	submitRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:participations:submit:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	SubmitSuccessSchema	"Participation request submitted"
//	@Success		200	{object}	SubmitSuccessSchema	"Command replayed"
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
//	@Router			/api/v1/merchant/participations [post]
func (rs *resource) submit(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	var req submitRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.Submit(c.Request.Context(), merchantparticipationuc.SubmitInput{
		Auth:           auth,
		CommandID:      req.CommandID,
		IdempotencyKey: req.IdempotencyKey,
		Payload:        req.payload(),
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondSubmit(c, output.Replayed, toMerchantSubmitResponse(output))
}
