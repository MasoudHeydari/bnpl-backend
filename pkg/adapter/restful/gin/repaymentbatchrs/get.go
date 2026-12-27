package repaymentbatchrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

//	@Summary		Get repayment batch
//	@Description	Authenticated customer endpoint; internal Financial identifiers and accounting references are never exposed.
//	@Tags			Payments
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string	true	"Stable Identity subject id"	Format(uuid)
//	@Param			x-auth-tenant-id	header		string	true	"Authenticated tenant"			Format(uuid)
//	@Param			x-auth-context-id	header		string	true	"Authenticated context"			Format(uuid)
//	@Param			x-auth-permissions	header		string	true	"Gateway permissions"			example(bnpl:payments:read:self)
//	@Param			X-Trace-Id			header		string	false	"Trace ID"
//	@Param			X-Request-Id		header		string	false	"Request ID"
//	@Param			X-Correlation-Id	header		string	false	"Correlation ID"
//	@Param			id					path		string	true	"Repayment batch UUID"	Format(uuid)
//	@Success		200					{object}	BatchSuccessSchema
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set"
//	@Header			200					{string}	X-Request-Id		"Always set"
//	@Header			200					{string}	X-Correlation-Id	"Always set"
//	@Header			400					{string}	X-Trace-Id			"Always set"
//	@Header			400					{string}	X-Request-Id		"Always set"
//	@Header			400					{string}	X-Correlation-Id	"Always set"
//	@Header			401					{string}	X-Trace-Id			"Always set"
//	@Header			401					{string}	X-Request-Id		"Always set"
//	@Header			401					{string}	X-Correlation-Id	"Always set"
//	@Header			403					{string}	X-Trace-Id			"Always set"
//	@Header			403					{string}	X-Request-Id		"Always set"
//	@Header			403					{string}	X-Correlation-Id	"Always set"
//	@Header			404					{string}	X-Trace-Id			"Always set"
//	@Header			404					{string}	X-Request-Id		"Always set"
//	@Header			404					{string}	X-Correlation-Id	"Always set"
//	@Header			409					{string}	X-Trace-Id			"Always set"
//	@Header			409					{string}	X-Request-Id		"Always set"
//	@Header			409					{string}	X-Correlation-Id	"Always set"
//	@Header			500					{string}	X-Trace-Id			"Always set"
//	@Header			500					{string}	X-Request-Id		"Always set"
//	@Header			500					{string}	X-Correlation-Id	"Always set"
//	@Security		PermissionAuth
//	@Router			/api/v1/repayment-batches/{id} [get]
//
// Get reports BNPL's durable local status without exposing FC internal IDs.
// A background reconciliation task independently refreshes this projection.
func (rs *resource) Get(c *gin.Context) {
	id, auth, ok := input(c)
	if !ok {
		return
	}

	row, err := rs.uc.RequireCustomerBatch(c.Request.Context(), auth.SubjectID.AsExternalSubjectID(), id)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		"REPAYMENT_BATCH_RETRIEVED",
		serdser.SuccessMessageRepaymentBatchRetrieved,
		statusResponse{
			ID:               row.ID,
			Status:           string(row.Status),
			TotalAmountMinor: row.TotalAmountMinor,
			Currency:         string(row.Currency),
		},
	)
}
