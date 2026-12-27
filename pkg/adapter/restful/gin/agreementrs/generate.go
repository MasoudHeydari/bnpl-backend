package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// generate handles POST /api/v1/admin/agreements/generate.
//
//	@Summary		Generate an agreement
//	@Description	Reserves the authoritative party and commercial facts with the exact published template, renders and stores one immutable PDF.
//
// @Description Issues a pending_acceptance agreement. The request cannot supply party or commercial snapshots.
//
//	@Description	The command_id makes the command idempotent: replaying it returns the original agreement with HTTP 200 without rendering again; reusing it for different inputs is a conflict.
//	@Description	Requires bnpl:agreements:manage:any.
//	@Tags			Agreements Admin
//	@Accept			json
//	@Produce		json
//	@Param			request	body	generateRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	OutputSuccessSchema	"Agreement generated"
//	@Success		200	{object}	OutputSuccessSchema	"Command replayed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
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
//	@Header		503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreements/generate [post]
func (rs *resource) generate(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req generateRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.GenerateAgreement(c.Request.Context(), req.input(actor))
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	status := http.StatusCreated
	if output.Replayed {
		status = http.StatusOK
	}

	respondWrite(c, status, toOutputResponse(output, true))
}
