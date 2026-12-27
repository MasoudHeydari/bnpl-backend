package merchanteligibilityrs

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

// requestChannel handles POST /api/v1/merchant/purchasechanneleligibilities.
//
//	@Summary		Request purchase channel eligibility
//	@Description	Requests eligibility of the authenticated merchant for a purchase channel. Repeating a request while it is requested or approved returns the stored eligibility with replayed=true.
//	@Description	Requires bnpl:merchant:purchasechanneleligibilities:request:merchant.
//	@Tags			Merchant Eligibilities
//	@Accept			json
//	@Produce		json
//	@Param			request	body	requestChannelRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:merchant:purchasechanneleligibilities:request:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	ChannelSuccessSchema	"Eligibility requested"
//	@Success		200	{object}	ChannelSuccessSchema	"Request replayed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		201	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/purchasechanneleligibilities [post]
func (rs *resource) requestChannel(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	var req requestChannelRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	output, err := rs.uc.RequestChannel(c.Request.Context(), merchanteligibilityuc.RequestChannelInput{
		Auth:      auth,
		Channel:   req.Channel,
		CommandID: commandID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRequest(c, output.Replayed, toChannelOutputResponse(output.Eligibility, output.Replayed))
}
