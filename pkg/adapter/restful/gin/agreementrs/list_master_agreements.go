package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// listMasterAgreements returns offered V1 Master PDFs in the authenticated Merchant workspace.
//
//	@Summary		List my issued Master agreements (Development only)
//	@Description	Requires bnpl:agreements:read:merchant and merchant-wide workspace. Follow document_path to download the exact PDF.
//	@Tags			Merchant Master Development
//	@Produce		json
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:read:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{object}	masterListEnvelope
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/master-agreements [get]
func (rs developmentMasterResource) listMasterAgreements(c *gin.Context) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return
	}

	items, err := rs.merchant.ListMaster(c.Request.Context(), merchantID)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	out := make([]masterDocumentResponse, 0, len(items))
	for _, item := range items {
		out = append(out, masterDocument(item))
	}

	respondRead(c, out)
}
