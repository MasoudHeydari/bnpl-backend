package merchantparticipationrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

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
