package repaymentbatchrs

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

//	@Summary		Create repayment batch
//	@Description	Authenticated customer endpoint; internal Financial identifiers and accounting references are never exposed.
//	@Tags			Payments
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string						true	"Stable Identity subject id"	Format(uuid)
//	@Param			x-auth-tenant-id	header		string						true	"Authenticated tenant"			Format(uuid)
//	@Param			x-auth-context-id	header		string						true	"Authenticated context"			Format(uuid)
//	@Param			x-auth-permissions	header		string						true	"Gateway permissions"			example(bnpl:payments:start:self)
//	@Param			X-Trace-Id			header		string						false	"Trace ID"
//	@Param			X-Request-Id		header		string						false	"Request ID"
//	@Param			X-Correlation-Id	header		string						false	"Correlation ID"
//	@Param			Idempotency-Key		header		string						true	"Idempotency token"
//	@Param			body				body		CreateBatchRequestSchema	true	"Installment IDs"
//	@Success		202					{object}	BatchSuccessSchema
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
//	@Header			202					{string}	X-Trace-Id			"Always set"
//	@Header			202					{string}	X-Request-Id		"Always set"
//	@Header			202					{string}	X-Correlation-Id	"Always set"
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
//	@Header			503					{string}	X-Trace-Id			"Always set"
//	@Header			503					{string}	X-Request-Id		"Always set"
//	@Header			503					{string}	X-Correlation-Id	"Always set"
//	@Security		PermissionAuth
//	@Router			/api/v1/repayment-batches [post]
//
// Create handles POST /api/v1/repayment-batches. A missing FC provisioning
// integration returns a service-unavailable error and creates no payment.
func (rs *resource) Create(c *gin.Context) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authenticated customer required")))
		return
	}

	key := c.GetHeader(header.IdempotencyKey)
	if key == "" || len(key) > 256 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return
	}

	var req createRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	ids := make([]model.InstallmentID, 0, len(req.InstallmentIDs))
	for _, raw := range req.InstallmentIDs {
		id, err := model.ParseInstallmentID(raw)
		if err != nil || id.IsZero() {
			serdser.SerValidationErr(c, "installment_ids", "validation.installment_id_invalid")
			return
		}

		ids = append(ids, id)
	}

	row, err := rs.uc.CreateForCustomer(
		c.Request.Context(), auth.SubjectID.AsExternalSubjectID(), ids, key,
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusAccepted,
		"REPAYMENT_BATCH_CREATED",
		serdser.SuccessMessageRepaymentBatchCreated,
		statusResponse{
			ID:               row.ID,
			Status:           string(row.Status),
			TotalAmountMinor: row.TotalAmountMinor,
			Currency:         string(row.Currency),
		},
	)
}
