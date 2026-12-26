package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// StatusSuccessSchema documents the read-only participation projection envelope.
type StatusSuccessSchema struct {
	Data merchantparticipationuc.StatusOutput `json:"data"`
	Meta serdser.SuccessMetaNoPagination      `json:"meta"`
}

// getStatus returns the authenticated workspace's current BNPL participation.
//
//	@Summary		Get merchant participation status
//	@Description	Returns local enrollment, agreement, eligibility and readiness in one read-only projection. An unenrolled merchant receives HTTP 200.
//	@Description	readiness.commercial_terms_ready requires complete persisted commercial terms; pending and denied proposals cannot satisfy it.
//	@Description	Local readiness needs a current approved executable plan within the merchant repayment tenure.
//	@Description	FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS identifies an approved plan over the cap when none qualifies; eligibility is not changed.
//	@Description	External settlement readiness may be unknown and local readiness is not sales authorization.
//	@Description	Requires bnpl:merchant:participations:read:merchant and a trusted merchant-wide workspace.
//	@Tags			Merchant Participations
//	@Produce		json
//	@Param			x-auth-subject-id	header	string	true	"Authenticated Identity Service actor UUID"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:participations:read:merchant)
//	@Success		200	{object}	StatusSuccessSchema
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Router			/api/v1/merchant/participation/status [get]
func (rs *resource) getStatus(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	output, err := rs.uc.GetStatus(c.Request.Context(), auth)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantParticipationRetrieved,
		serdser.SuccessMessageMerchantParticipationRetrieved,
		output,
	)
}
