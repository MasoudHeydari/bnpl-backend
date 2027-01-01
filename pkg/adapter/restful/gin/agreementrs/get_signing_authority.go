package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// getSigningAuthority handles GET /api/v1/admin/signing-authorities/{signing_authority_id}.
//
//	@Summary Get a signing authority version
//	@Description Returns the specified version, with validation and approval provenance but no private storage key.
//	@Description Requires bnpl:signingauthorities:read:any.
//	@Tags Signing Authorities
//	@Produce json
//	@Param signing_authority_id path string true "Signing authority version UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:read:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Request trace ID"
//	@Header 200 {string} X-Request-Id "Request ID"
//	@Header 200 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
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
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signing-authorities/{signing_authority_id} [get]
func (rs *resource) getSigningAuthority(c *gin.Context) {
	id, ok := authorityIDParam(c)
	if !ok {
		return
	}

	out, err := rs.uc.GetSigningAuthority(c.Request.Context(), id)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondRead(c, toSigningAuthorityResponse(out))
}
