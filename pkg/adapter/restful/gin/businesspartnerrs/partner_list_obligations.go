package businesspartnerrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
)

// partnerListObligations handles GET /api/v1/business-partners/{business_partner_id}/obligations.
//
//	@Summary		List my business partner obligations
//	@Description	Returns the contracts the business partner historically stood behind, newest first, with their unpaid installments. Contracts of terminated memberships and expired guarantees are included. An empty list is HTTP 200, not 404.
//	@Description	The caller must hold an approved, currently valid signing authority for the partner; otherwise the request is forbidden.
//	@Description	Requires bnpl:obligations:read:businesspartner.
//	@Tags			Business Partner Panel
//	@Produce		json
//	@Param			business_partner_id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			limit	query	int	false	"Page size, 1 to 99 (default 10)"	minimum(1) maximum(99)
//	@Param			after_id	query	string	false	"Keyset cursor: last contract_id from the previous page"	format(uuid)
//	@Param			after_created_at	query	string	false	"Keyset cursor: last contract_created_at (RFC3339Nano) from the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated operator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:obligations:read:businesspartner)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ObligationListSuccessSchema	"Obligations listed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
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
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/business-partners/{business_partner_id}/obligations [get]
func (rs *resource) partnerListObligations(c *gin.Context) {
	rs.listObligations(c, businesspartnerobligationuc.PartnerOperatorAccess)
}
