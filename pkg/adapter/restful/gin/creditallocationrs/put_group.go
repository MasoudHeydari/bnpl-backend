package creditallocationrs

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// PutGroup handles PUT /api/v1/admin/credits/groups/{group_code}.
//
//	@Summary		Create or update group; existing credits are unchanged
//	@Description	Requires bnpl:credit:allocations:manage:any.
//	@Tags			Credit Allocation Admin
//	@Produce		json
//	@Accept			json
//	@Param			group_code			path		string			true	"group_code"
//	@Param			x-auth-subject-id	header		string			true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string			true	"Authenticated tenant UUID"												format(uuid)
//	@Param			x-auth-context-id	header		string			true	"Authenticated business-context UUID"									format(uuid)
//
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:credit:allocations:manage:any)
//
//	@Param			X-Trace-Id			header		string			false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string			false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string			false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		groupRequest	true	"Request body"
//	@Success		200					{object}	PutGroupSuccessSchema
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
//	@Param			Idempotency-Key	header	string	true	"Canonical nonzero command UUID; reuse on retries"	format(uuid)
//	@Router			/api/v1/admin/credits/groups/{group_code} [put]
func (rs *resource) PutGroup(c *gin.Context) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	a, ok := actor(c)
	if !ok {
		return
	}
	var req groupRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	out, err := rs.allocation.PutGroup(
		c.Request.Context(),
		commandID,
		c.Param("group_code"),
		req.Name,
		*req.Enabled,
		a,
	)
	write(c, toCreditGroupResponse(out), err)
}
