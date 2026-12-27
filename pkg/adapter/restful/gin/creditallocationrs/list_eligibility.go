package creditallocationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ListEligibility handles GET /api/v1/admin/credits/eligibility.
//
//	@Summary		List eligibility entries; cursor is the last entry ID
//	@Description	Requires bnpl:credit:allocations:read:any.
//	@Tags			Credit Allocation Admin
//	@Produce		json
//	@Param			group_code			query		string	false	"group_code"
//	@Param			after				query		string	false	"after"	format(uuid)
//	@Param			limit				query		integer	false	"limit"
//	@Param			x-auth-subject-id	header		string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string	true	"Authenticated tenant UUID"												format(uuid)
//	@Param			x-auth-context-id	header		string	true	"Authenticated business-context UUID"									format(uuid)
//
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:credit:allocations:read:any)
//
//	@Param			X-Trace-Id			header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	ListEligibilitySuccessSchema
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Security		PermissionAuth
//
// @Header 200 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 200 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 200 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 400 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 400 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 400 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 401 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 401 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 401 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 403 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 403 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 403 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 404 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 404 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 404 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 409 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 409 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 409 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 422 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 422 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 422 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
// @Header 500 {string} X-Trace-Id "Always set: reuse inbound value or generate"
// @Header 500 {string} X-Request-Id "Always set: reuse inbound value or generate"
// @Header 500 {string} X-Correlation-Id "Always set: reuse inbound value or generate"
//
//	@Router			/api/v1/admin/credits/eligibility [get]
func (rs *resource) ListEligibility(c *gin.Context) {
	n, ok := limit(c)
	if !ok {
		return
	}
	var group *string
	if v := c.Query("group_code"); v != "" {
		group = &v
	}
	var after *uuid.UUID
	if v := c.Query("after"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			bad(c, "after")
			return
		}
		after = &id
	}
	out, err := rs.allocation.ListEligibility(c.Request.Context(), group, after, n)
	read(c, serdser.MapSlice(out, toCreditEligibilityEntryResponse), err)
}
