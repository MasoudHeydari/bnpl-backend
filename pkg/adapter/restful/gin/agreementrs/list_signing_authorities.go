package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// listSigningAuthorities handles GET /api/v1/admin/signingauthorities.
//
//	@Summary List signing authority history
//	@Description Returns every version for the requested merchant profile or business partner. An empty result is 200.
//	@Description Requires bnpl:signingauthorities:read:any.
//	@Tags Signing Authorities
//	@Produce json
//	@Param party_type query string true "Authority party type" Enums(merchant,business_partner)
//	@Param party_id query string true "Internal party UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:read:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthorityListSuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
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
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities [get]
func (rs *resource) listSigningAuthorities(c *gin.Context) {
	partyID, err := uuid.Parse(c.Query("party_id"))
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("party_id")))
		return
	}

	out, err := rs.uc.ListSigningAuthorityHistory(c.Request.Context(), model.AgreementPartyType(c.Query("party_type")), partyID)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondRead(c, out)
}
