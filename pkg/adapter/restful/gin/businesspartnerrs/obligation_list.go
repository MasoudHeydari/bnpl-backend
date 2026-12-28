package businesspartnerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
)

func (rs *resource) listObligations(c *gin.Context, access businesspartnerobligationuc.Access) {
	input, limit, ok := toListObligationsInput(c, access)
	if !ok {
		return
	}

	obligations, err := rs.obligationUC.List(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.SerKeyset(
		c,
		http.StatusOK,
		serdser.SuccessCodeBusinessPartnerObligationsRetrieved,
		serdser.SuccessMessageBusinessPartnerObligationsListed,
		pagination.NewKeysetPage(toObligationResponses(obligations), limit, obligationCursor),
	)
}
