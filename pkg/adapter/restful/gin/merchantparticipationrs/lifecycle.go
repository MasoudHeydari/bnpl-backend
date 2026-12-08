package merchantparticipationrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

type participationStatusRequest struct {
	OutletID    model.ExternalOutletID `json:"outlet_id,omitempty" swaggertype:"string" format:"uuid"`
	ReasonCodes []string               `json:"reason_codes,omitempty" binding:"max=20"`
}

// activate activates BNPL participation without granting products or channels.
//
//	@Summary	Activate a merchant's approved BNPL participation
//	@Description	Requires a current authorized selling outlet and an effective governing agreement with all exact-document acceptances. Does not grant products or channels.
//	@Tags	Merchant Participations
//	@Accept	json
//	@Produce	json
//	@Param	id	path	string	true	"Participation request UUID"	format(uuid)
//	@Param	Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param	request	body	participationStatusRequest	true	"Outlet selection and optional reason codes"
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ReviewSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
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
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//
// @Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
// @Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
// @Param x-auth-permissions header string true "Gateway permissions" example(bnpl:merchant:participations:manage:any)
//
//	@Security	PermissionAuth
//	@Router	/api/v1/admin/merchant/participations/{id}/activate [post]
func (rs *resource) activate(c *gin.Context) { rs.participationStatus(c, rs.uc.Activate) }

// suspend prevents new BNPL origination, never existing repayments.
//
//	@Summary	Suspend a merchant's BNPL participation
//	@Description	Blocks new BNPL origination without changing prior obligations, repayments, accepted agreements, or eligibility history.
//	@Tags	Merchant Participations
//	@Accept	json
//	@Produce	json
//	@Param	id	path	string	true	"Participation request UUID"	format(uuid)
//	@Param	Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param	request	body	participationStatusRequest	true	"Optional reason codes; no outlet"
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ReviewSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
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
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//
// @Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
// @Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
// @Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
// @Param x-auth-permissions header string true "Gateway permissions" example(bnpl:merchant:participations:manage:any)
//
//	@Security	PermissionAuth
//	@Router	/api/v1/admin/merchant/participations/{id}/suspend [post]
func (rs *resource) suspend(c *gin.Context) { rs.participationStatus(c, rs.uc.Suspend) }

func (rs *resource) participationStatus(c *gin.Context, run func(context.Context, merchantparticipationuc.ActivationInput) (merchantparticipationuc.ReviewOutput, error)) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	id, ok := requestIDParam(c)
	if !ok {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var req participationStatusRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	result, err := run(c.Request.Context(), merchantparticipationuc.ActivationInput{
		Auth: auth, CommandID: command, RequestID: id, OutletID: req.OutletID, ReasonCodes: req.ReasonCodes,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondReview(c, toReviewResponse(result))
}
