package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// accept records the actor's explicit acknowledgment of the exact document.
//
//	@Summary		Acknowledge my issued Master PDF (Development only)
//	@Description	Requires bnpl:agreements:accept:merchant and merchant-wide workspace. Returns the same receipt on command replay; never activates the agreement.
//	@Tags			Merchant Master Development
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Agreement UUID"	format(uuid)
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			request	body	acceptMasterRequest	true	"Explicit acknowledgment of the exact issued PDF"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:accept:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{object}	masterReceiptEnvelope
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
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
//	@Router			/api/v1/merchant/master-agreements/{id}/accept [post]
func (rs developmentMasterResource) acceptMaster(c *gin.Context) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return
	}

	id, ok := agreementIDParam(c, "id")
	if !ok {
		return
	}

	var req acceptMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	r, err := rs.merchant.RecordMerchantMasterConsent(c.Request.Context(), merchantID, command, model.PointTermsAcknowledgment{
		AgreementID: id, Accepted: req.Accepted, TemplateID: req.TemplateID, TemplateVersion: req.TemplateVersion,
		DocumentSHA256: req.DocumentSHA256,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeAgreementAccepted, serdser.SuccessMessageAgreementAccepted, masterReceiptResponse{
		CommandID: r.CommandID, AgreementID: r.Agreement.ID, TemplateID: r.Agreement.TemplateID,
		TemplateVersion: r.Agreement.TemplateVersion, DocumentSHA256: r.Agreement.DocumentSHA256,
		AcknowledgedAt: r.AcknowledgedAt,
	})
}
