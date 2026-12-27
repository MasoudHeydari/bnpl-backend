package businesspartnerrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

// command runs a membership command whose body is only a command id.
func (rs *resource) command(
	c *gin.Context,
	run func(context.Context, businesspartnermembershipuc.MembershipInput) (businesspartnermembershipuc.Output, error),
) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	membershipID, ok := membershipIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req commandRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	output, err := run(c.Request.Context(), businesspartnermembershipuc.MembershipInput{
		BusinessPartnerID: partnerID,
		MembershipID:      membershipID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}
