package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// inspectArtifact checks the artifact for one existing agreement.
//
//	@Summary		Inspect an agreement artifact without downloading it
//	@Description	Requires bnpl:agreements:read:any. Never repairs, deletes, or returns legal content or storage locations.
//	@Tags			Agreements Admin
//	@Produce		json
//	@Param			agreement_id	path	string	true	"Agreement UUID"	format(uuid)
//	@Param			older_than	query	string	false	"Treat reservations before this RFC3339 instant as older"
//	@Param			x-auth-subject-id	header	string	true	"Verified subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Verified tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Verified context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Verified gateway permissions"	example(bnpl:agreements:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{object}	artifactInspectionSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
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
//	@Header		503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreements/{agreement_id}/artifact-inspection [get]
func (rs *resource) inspectArtifact(c *gin.Context) {
	id, olderThan, ok := artifactInspectionParams(c)
	if !ok {
		return
	}

	out, err := rs.uc.InspectArtifact(c.Request.Context(), id, olderThan)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondRead(c, toArtifactInspectionResponse(out))
}
