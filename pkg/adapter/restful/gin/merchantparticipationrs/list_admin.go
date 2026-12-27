package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// listAdmin handles GET /api/v1/admin/merchant/participations.
//
//	@Summary		List participation requests
//	@Description	Returns the participation review queue, newest first (created_at DESC, id DESC) with keyset pagination. Optionally filter by status and external merchant id.
//	@Description	An empty list is HTTP 200, not 404.
//	@Description	Requires bnpl:merchant:participations:read:any.
//	@Tags			Merchant Participations Admin
//	@Produce		json
//	@Param			status	query	string	false	"Filter by status"	Enums(submitted,under_review,approved,rejected,withdrawn)
//	@Param			external_merchant_id	query	string	false	"Filter by Merchant Service merchant UUID"	format(uuid)
//	@Param			limit	query	int	false	"Page size, 1 to 99 (default 10)"	minimum(1) maximum(99)
//	@Param			after_id	query	string	false	"Keyset cursor: last request id from the previous page"	format(uuid)
//	@Param			after_created_at	query	string	false	"Keyset cursor: last request created_at (RFC3339Nano) from the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:participations:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	AdminListSuccessSchema	"Participation requests listed"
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
//	@Router			/api/v1/admin/merchant/participations [get]
func (rs *resource) listAdmin(c *gin.Context) {
	filter, ok := adminFilterFromQuery(c)
	if !ok {
		return
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return
	}

	fetch, limit := pagination.KeysetWindow(page)

	requests, err := rs.uc.AdminList(c.Request.Context(), merchantparticipationuc.AdminListInput{
		Filter: filter,
		Page:   fetch,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.SerKeyset(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantParticipationRetrieved,
		serdser.SuccessMessageMerchantParticipationRetrieved,
		pagination.NewKeysetPage(toAdminResponses(requests), limit, adminCursor),
	)
}
