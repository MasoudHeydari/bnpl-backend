package repaymentbatchrs

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

type statusResponse struct {
	ID               uuid.UUID `json:"id"`
	Status           string    `json:"status"`
	TotalAmountMinor uint64    `json:"total_amount_minor"`
	Currency         string    `json:"currency"`
}

type startResponse struct {
	ID          uuid.UUID `json:"id"`
	Status      string    `json:"status"`
	RedirectURL string    `json:"redirect_url,omitempty"`
}

func input(c *gin.Context) (uuid.UUID, permission.AuthContext, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authenticated customer is required")))
		return uuid.Nil, permission.AuthContext{}, false
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		serdser.SerValidationErr(c, "id", "validation.repayment_batch_id_invalid")
		return uuid.Nil, permission.AuthContext{}, false
	}

	return id, auth, true
}

// Create takes only BNPL installment IDs. The server loads authoritative
// customer obligations, validates their payable amounts and resolves FC
// economic references using a trusted service, never customer-supplied rules.
type createRequest struct {
	InstallmentIDs []string `json:"installment_ids" binding:"required,min=1,max=50"`
}
