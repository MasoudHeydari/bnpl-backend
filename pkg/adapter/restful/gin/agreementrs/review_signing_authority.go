package agreementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// reviewSigningAuthority handles POST /api/v1/admin/signingauthorities/{authority_id}/{action}.
//
//	@Summary Review or change a signing authority
//	@Description	Validates file integrity and records reviewer action. Approval requires prior validation and a reviewer distinct from both the submitter and validator. Replaced
//	@Description	and revoked versions remain available in history.
//	@Description Requires bnpl:signingauthorities:review:any.
//	@Tags Signing Authorities
//	@Accept json
//	@Produce json
//	@Param authority_id path string true "Signing authority version UUID" format(uuid)
//	@Param action path string true "Lifecycle action" Enums(validate,approve,reject,revoke,expire)
//	@Param request body reviewAuthorityRequest true "Idempotent command"
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:review:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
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
//	@Router /api/v1/admin/signingauthorities/{authority_id}/{action} [post]
func (rs *resource) reviewSigningAuthority(c *gin.Context) {
	id, ok := authorityIDParam(c)
	if !ok {
		return
	}

	var body reviewAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return
	}

	out, err := rs.uc.ReviewSigningAuthority(c.Request.Context(), agreementuc.ReviewAuthorityInput{
		AuthorityID: id, CommandID: body.CommandID, Action: agreementuc.SigningAuthorityAction(c.Param("action")),
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, out)
}
