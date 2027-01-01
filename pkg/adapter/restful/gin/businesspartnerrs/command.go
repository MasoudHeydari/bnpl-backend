package businesspartnerrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

// command runs a membership command whose body is only a command id.
func (rs *resource) command(
	c *gin.Context,
	run func(context.Context, businesspartnermembershipuc.MembershipInput) (businesspartnermembershipuc.Output, error),
) {
	input, ok := toCommandInput(c)
	if !ok {
		return
	}

	output, err := run(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, toCommandResponse(output))
}
