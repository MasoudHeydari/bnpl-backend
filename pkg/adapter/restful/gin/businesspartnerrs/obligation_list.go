package businesspartnerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
)

func (rs *resource) listObligations(c *gin.Context, access businesspartnerobligationuc.Access) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	actor, ok := subjectFromContext(c)
	if !ok {
		return
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return
	}

	fetch, limit := pagination.KeysetWindow(page)

	obligations, err := rs.obligationUC.List(c.Request.Context(), businesspartnerobligationuc.ListInput{
		BusinessPartnerID: partnerID,
		Access:            access,
		ActorSubjectID:    actor,
		Page:              fetch,
	})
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
