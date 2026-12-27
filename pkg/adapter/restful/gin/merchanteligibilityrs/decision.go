package merchanteligibilityrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

// decideFinancing applies an administrator action to a financing eligibility.
func (rs *resource) decideFinancing(c *gin.Context, action merchanteligibilityuc.Action) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return
	}

	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	var req decideFinancingRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.DecideFinancing(c.Request.Context(), merchanteligibilityuc.DecideFinancingInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		FinancingPlanID:   planID,
		VersionID:         req.VersionID,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toFinancingDecisionResponse(output))
}

// decideChannel applies an administrator action to a channel eligibility.
func (rs *resource) decideChannel(c *gin.Context, action merchanteligibilityuc.Action) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return
	}

	channel, ok := channelParam(c)
	if !ok {
		return
	}

	var req decideRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := rs.uc.DecideChannel(c.Request.Context(), merchanteligibilityuc.DecideChannelInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		Channel:           channel,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toChannelDecisionResponse(output))
}
