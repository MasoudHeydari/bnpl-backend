package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// listAgreements handles GET /api/v1/admin/agreements.
//
//	@Summary		List agreements
//	@Description	Returns agreements matching the optional filters. An empty list is HTTP 200, not 404.
//	@Description	Requires bnpl:agreements:read:any.
//	@Tags			Agreements Admin
//	@Produce		json
//	@Param			agreement_type	query	string	false	"Filter by agreement type"	Enums(merchant_cooperation,organizational_credit_guarantee)
//	@Param			status	query	string	false	"Filter by agreement status"	Enums(draft,pending_acceptance,active,suspended,expired,terminated,superseded)
//	@Param			merchant_profile_id	query	string	false	"Filter by BNPL merchant profile UUID"	format(uuid)
//	@Param			business_partner_id	query	string	false	"Filter by business partner UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ListSuccessSchema	"Agreements listed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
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
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreements [get]
func (rs *resource) listAgreements(c *gin.Context) {
	filter, ok := agreementFilterFromQuery(c)
	if !ok {
		return
	}

	agreements, err := rs.uc.ListAgreements(c.Request.Context(), filter)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, toAgreementResponses(agreements, true))
}
