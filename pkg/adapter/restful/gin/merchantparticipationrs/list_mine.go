package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// listMine handles GET /api/v1/merchant/participations.
//
//	@Summary		List my participation requests
//	@Description	Returns the participation requests of the authenticated merchant, newest first (created_at DESC, id DESC) with keyset pagination.
//	@Description	An empty list is HTTP 200, not 404.
//	@Description	Requires bnpl:merchant:participations:read:merchant.
//	@Tags			Merchant Participations
//	@Produce		json
//	@Param			limit	query	int	false	"Page size, 1 to 99 (default 10)"	minimum(1) maximum(99)
//	@Param			after_id	query	string	false	"Keyset cursor: last request id from the previous page"	format(uuid)
//	@Param			after_created_at	query	string	false	"Keyset cursor: last request created_at (RFC3339Nano) from the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:participations:read:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	MerchantListSuccessSchema	"Participation requests listed"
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
//	@Router			/api/v1/merchant/participations [get]
func (rs *resource) listMine(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return
	}

	fetch, limit := pagination.KeysetWindow(page)

	requests, err := rs.uc.ListMine(c.Request.Context(), merchantparticipationuc.ListMineInput{
		Auth: auth,
		Page: fetch,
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
		pagination.NewKeysetPage(toMerchantResponses(requests), limit, merchantCursor),
	)
}
