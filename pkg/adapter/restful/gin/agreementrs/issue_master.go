package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// issue issues an immutable Master PDF from an exact sealed draft.
//
//	@Summary		Issue an initial Merchant Master (Development only)
//	@Description	Requires bnpl:agreements:manage:any. Stores an actual PDF and opens explicit acknowledgment. Does not accept or activate the agreement.
//	@Tags			Merchant Master Development
//	@Accept			json
//	@Produce		json
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			request	body	issueMasterRequest	true	"Exact sealed draft and template"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		201	{object}	masterIssueEnvelope
//	@Success		200	{object}	masterIssueEnvelope
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreements/merchant-master/issue [post]
func (rs developmentMasterResource) issueMaster(c *gin.Context) {
	var req issueMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	out, err := rs.uc.GenerateMerchantMaster(c.Request.Context(), rs.drafts, agreementuc.GenerateMerchantMasterInput{
		CommandID: command, MerchantID: req.MerchantID, DraftID: req.DraftID,
		DraftRevision: req.DraftRevision, TemplateCode: req.TemplateCode,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	status := http.StatusCreated
	if out.Replayed {
		status = http.StatusOK
	}
	respondWrite(c, status, masterDocument(out.Agreement))
}
