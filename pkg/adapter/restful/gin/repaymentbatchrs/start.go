package repaymentbatchrs

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

//	@Summary		Start repayment batch
//	@Description	Authenticated customer endpoint; internal Financial identifiers and accounting references are never exposed.
//	@Tags			Payments
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string	true	"Stable Identity subject id"	Format(uuid)
//	@Param			x-auth-tenant-id	header		string	true	"Authenticated tenant"			Format(uuid)
//	@Param			x-auth-context-id	header		string	true	"Authenticated context"			Format(uuid)
//	@Param			x-auth-permissions	header		string	true	"Gateway permissions"			example(bnpl:payments:start:self)
//	@Param			X-Trace-Id			header		string	false	"Trace ID"
//	@Param			X-Request-Id		header		string	false	"Request ID"
//	@Param			X-Correlation-Id	header		string	false	"Correlation ID"
//	@Param			id					path		string	true	"Repayment batch UUID"	Format(uuid)
//	@Param			Idempotency-Key		header		string	true	"Idempotency token"
//	@Success		202					{object}	StartBatchSuccessSchema
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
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
//	@Security		PermissionAuth
//	@Router			/api/v1/repayment-batches/{id}/start [post]
//
// Start uses server-configured payment destination/provider, never the
// browser's return URL or an untrusted merchant-provided provider code.
func (rs *resource) Start(c *gin.Context) {
	id, auth, ok := input(c)
	if !ok {
		return
	}

	key := c.GetHeader(header.IdempotencyKey)
	if key == "" || len(key) > 256 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return
	}

	if rs.providerCode == "" || !rs.urls.IsComplete() {
		serdser.SerErr(c, cerr.InternalError(fmt.Errorf("repayment provider/return URL are not configured")))
		return
	}

	result, err := rs.uc.StartForCustomer(c.Request.Context(), auth.SubjectID.AsExternalSubjectID(),
		id, key, rs.providerCode, rs.urls)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusAccepted,
		"REPAYMENT_BATCH_STARTED",
		serdser.SuccessMessageRepaymentBatchStarted,
		startResponse{
			ID:          id,
			Status:      string(result.Status),
			RedirectURL: result.PaymentLink,
		},
	)
}
