package creditallocationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ImportEligibility handles POST /api/v1/admin/credits/eligibility/import.
//
//	@Summary		Atomically import a JSON array (default 1000 items and 2 MiB); null group removes membership
//	@Description	Requires bnpl:credit:allocations:manage:any.
//	@Tags			Credit Allocation Admin
//	@Produce		json
//	@Accept			json
//	@Param			x-auth-subject-id	header		string									true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string									true	"Authenticated tenant UUID"												format(uuid)
//	@Param			x-auth-context-id	header		string									true	"Authenticated business-context UUID"									format(uuid)
//
// @Param x-auth-permissions header string true "Comma-separated gateway permissions" example(bnpl:credit:allocations:manage:any)
//
//	@Param			X-Trace-Id			header		string									false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string									false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string									false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		[]eligibilityRequest	true	"Eligibility entries (maximum configured by environment)"
//	@Success		200					{object}	ImportEligibilitySuccessSchema
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Failure		413					{object}	serdser.ErrorResponse
//	@Header			413					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			413					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			413					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Param			Idempotency-Key	header	string	true	"Canonical nonzero command UUID; reuse on retries"	format(uuid)
//	@Router			/api/v1/admin/credits/eligibility/import [post]
func (rs *resource) ImportEligibility(c *gin.Context) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	a, ok := actor(c)
	if !ok {
		return
	}
	if !requireJSON(c) {
		return
	}
	if c.Request.ContentLength > rs.importMaxBodyBytes {
		jsonBodyError(c, &http.MaxBytesError{Limit: rs.importMaxBodyBytes})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, rs.importMaxBodyBytes)
	rows, err := parseEligibilityJSON(c.Request.Body, rs.importMaxItems)
	if err != nil {
		jsonBodyError(c, err)
		return
	}

	out, err := rs.allocation.ImportEligibility(c.Request.Context(), commandID, rows, a)
	write(c, serdser.MapSlice(out, toCreditEligibilityEntryResponse), err)
}
