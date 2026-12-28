package merchanteligibilityrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

// decideFinancing applies an administrator action to a financing eligibility.
func (rs *resource) decideFinancing(c *gin.Context, action merchanteligibilityuc.Action) {
	input, ok := toDecideFinancingInput(c, action)
	if !ok {
		return
	}

	output, err := rs.uc.DecideFinancing(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toFinancingDecisionResponse(output))
}

// decideChannel applies an administrator action to a channel eligibility.
func (rs *resource) decideChannel(c *gin.Context, action merchanteligibilityuc.Action) {
	input, ok := toDecideChannelInput(c, action)
	if !ok {
		return
	}

	output, err := rs.uc.DecideChannel(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondDecision(c, http.StatusOK, toChannelDecisionResponse(output))
}
