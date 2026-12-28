package merchantparticipationrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func (rs *resource) participationStatus(c *gin.Context, run func(context.Context, merchantparticipationuc.ActivationInput) (merchantparticipationuc.ReviewOutput, error)) {
	input, ok := toParticipationStatusInput(c)
	if !ok {
		return
	}

	result, err := run(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondReview(c, toReviewResponse(result))
}
