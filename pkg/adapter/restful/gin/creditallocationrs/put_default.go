package creditallocationrs

import (
	"github.com/gin-gonic/gin"
)

// PutDefault handles PUT /api/v1/admin/credits/allocation/defaults.
//
//	@Summary		Enable or disable public risk assessment. Enabling is unavailable until a real assessor is implemented.
//	@Description	Requires bnpl:credit:allocations:manage:any.
//	@Tags			Credit Allocation Admin
//	@Produce		json
//	@Accept			json
//	@Param			x-auth-subject-id	header		string							true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string							true	"Authenticated tenant UUID"												format(uuid)
//	@Param			x-auth-context-id	header		string							true	"Authenticated business-context UUID"									format(uuid)
//
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:credit:allocations:manage:any)
//
//	@Param			X-Trace-Id			header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		defaultRequest	true	"Request body"
//	@Success		200					{object}	PutRuleSuccessSchema
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Failure		415					{object}	serdser.ErrorResponse
//	@Header			415					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			415					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			415					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Security		PermissionAuth
//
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
//	@Router			/api/v1/admin/credits/allocation/defaults [put]
func (rs *resource) PutDefault(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	var req defaultRequest
	if !bindRuleJSON(c, &req) {
		return
	}
	out, err := rs.allocation.PutDefault(c.Request.Context(), toDefaultInput(req), a)
	write(c, toCreditAllocationRuleResponse(out), err)
}
