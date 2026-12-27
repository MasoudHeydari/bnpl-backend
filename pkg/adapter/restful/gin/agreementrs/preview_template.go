package agreementrs

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// previewTemplate renders proposed HTML with server-generated sample data.
//
//	@Summary		Preview a proposed Merchant agreement template
//	@Description	Requires bnpl:agreements:manage:any. Does not publish or store the template, generate an agreement, or record acceptance.
//	@Tags			Agreement Templates Admin
//	@Accept			json
//	@Produce		application/pdf
//	@Param			request	body	templatePreviewRequest	true	"Proposed template version"
//	@Param			x-auth-subject-id	header	string	true	"Verified subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Verified tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Verified context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Verified gateway permissions"	example(bnpl:agreements:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{file}	file	"Non-authoritative preview PDF"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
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
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreementtemplates/preview [post]
func (rs *resource) previewTemplate(c *gin.Context) {
	const op = "agreementrs.resource.previewTemplate"
	var in templatePreviewRequest
	// Bound the incoming JSON before binding, including whitespace and escaped
	// data. The use case still bounds the decoded template and rendered HTML.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if err := c.ShouldBindWith(&in, binding.JSON); err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: invalid template preview input", op)))
		return
	}

	content, err := rs.uc.PreviewTemplate(c.Request.Context(), agreementuc.TemplatePreviewInput{
		Type: in.AgreementType, TemplateCode: in.TemplateCode, Version: in.Version, HTMLBody: in.HTMLBody,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", `attachment; filename="agreement-preview.pdf"`)
	c.Data(http.StatusOK, "application/pdf", content)
}
