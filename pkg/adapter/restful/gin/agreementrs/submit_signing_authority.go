package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// submitSigningAuthority handles POST /api/v1/admin/signingauthorities.
//
//	@Summary Submit a signing authority version
//	@Description Stores bounded PDF evidence privately, hashes it on the server and creates a pending review record. A valid predecessor may be named to propose a revised version.
//	@Description Requires bnpl:signingauthorities:manage:any.
//	@Tags Signing Authorities
//	@Accept json
//	@Produce json
//	@Param request body submitAuthorityRequest true "Proposed signer, scope and PDF evidence"
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:manage:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 201 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 201 {string} X-Trace-Id "Request trace ID"
//	@Header 201 {string} X-Request-Id "Request ID"
//	@Header 201 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 404 {string} X-Trace-Id "Request trace ID"
//	@Header 404 {string} X-Request-Id "Request ID"
//	@Header 404 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 409 {string} X-Trace-Id "Request trace ID"
//	@Header 409 {string} X-Request-Id "Request ID"
//	@Header 409 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 422 {string} X-Trace-Id "Request trace ID"
//	@Header 422 {string} X-Request-Id "Request ID"
//	@Header 422 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 503 {string} X-Trace-Id "Request trace ID"
//	@Header 503 {string} X-Request-Id "Request ID"
//	@Header 503 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities [post]
func (rs *resource) submitSigningAuthority(c *gin.Context) {
	const maxJSON = (agreementuc.MaxSigningAuthorityEvidenceBytes+2)/3*4 + 128<<10
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSON)
	var body submitAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return
	}

	out, err := rs.uc.SubmitSigningAuthority(c.Request.Context(), agreementuc.SubmitAuthorityInput{
		CommandID: body.CommandID, Signer: body.Signer, PartyType: body.PartyType, PartyID: body.PartyID, Scope: body.Scope,
		Title: body.Title, ValidFrom: body.ValidFrom, ValidTo: body.ValidTo, EvidenceSource: body.EvidenceSource,
		EvidenceReference: body.EvidenceReference, EvidenceDocument: body.EvidencePDF, SupersedesID: body.SupersedesID,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusCreated, out)
}
