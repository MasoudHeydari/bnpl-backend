package repaymentbatchrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

//	@Summary		Create repayment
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
//	@Param			body				body		CreateRepaymentRequestSchema	true	"Installment IDs"
//	@Success		202					{object}	PaymentSuccessSchema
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
//	@Router			/api/v1/repayments [post]
//
// Create handles POST /api/v1/repayments. A missing FC provisioning
// integration returns a service-unavailable error and creates no payment.
func (rs *resource) Create(c *gin.Context) {
	subject, ids, key, ok := toCreateParams(c)
	if !ok {
		return
	}

	row, err := rs.uc.CreateForCustomer(
		c.Request.Context(), subject, ids, key, rs.providerCode, rs.urls,
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	view := repaymentbatchuc.CustomerPaymentObservation{Batch: row}
	if observed, err := rs.uc.GetForCustomer(c.Request.Context(), subject, row.ID); err == nil {
		view = observed
	}
	serdser.Ser(
		c,
		http.StatusAccepted,
		"REPAYMENT_BATCH_CREATED",
		serdser.SuccessMessageRepaymentBatchCreated,
		toCustomerPaymentResponse(c.Request.Context(), view),
	)
}
