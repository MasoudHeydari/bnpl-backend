package repaymentbatchrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// @Summary		Retry SEP collection
// @Description	Explicit versioned customer disclosure and FC-owned admission for one accepted collection snapshot.
// @Tags			Payments
// @Accept			json
// @Produce		json
// @Param			x-auth-subject-id	header		string	true	"Stable Identity subject id"	Format(uuid)
// @Param			x-auth-tenant-id	header		string	true	"Authenticated tenant"			Format(uuid)
// @Param			x-auth-context-id	header		string	true	"Authenticated context"			Format(uuid)
// @Param			x-auth-permissions	header		string	true	"Gateway permissions"			example(bnpl:payments:start:self)
// @Param			X-Trace-Id			header		string	false	"Trace ID"
// @Param			X-Request-Id		header		string	false	"Request ID"
// @Param			X-Correlation-Id	header		string	false	"Correlation ID"
// @Param			id					path		string	true	"Repayment batch UUID"	Format(uuid)
// @Param			Idempotency-Key		header		string	true	"Idempotency token"
// @Param			body					body	RetryBatchRequestSchema	true	"Customer SEP retry consent"
// @Success		202					{object}	StartBatchSuccessSchema
// @Failure		400					{object}	serdser.ErrorResponse
// @Failure		401					{object}	serdser.ErrorResponse
// @Failure		403					{object}	serdser.ErrorResponse
// @Failure		404					{object}	serdser.ErrorResponse
// @Failure		409					{object}	serdser.ErrorResponse
// @Failure		500					{object}	serdser.ErrorResponse
// @Header			202					{string}	X-Trace-Id			"Always set"
// @Header			202					{string}	X-Request-Id		"Always set"
// @Header			202					{string}	X-Correlation-Id	"Always set"
// @Header			400					{string}	X-Trace-Id			"Always set"
// @Header			400					{string}	X-Request-Id		"Always set"
// @Header			400					{string}	X-Correlation-Id	"Always set"
// @Header			401					{string}	X-Trace-Id			"Always set"
// @Header			401					{string}	X-Request-Id		"Always set"
// @Header			401					{string}	X-Correlation-Id	"Always set"
// @Header			403					{string}	X-Trace-Id			"Always set"
// @Header			403					{string}	X-Request-Id		"Always set"
// @Header			403					{string}	X-Correlation-Id	"Always set"
// @Header			404					{string}	X-Trace-Id			"Always set"
// @Header			404					{string}	X-Request-Id		"Always set"
// @Header			404					{string}	X-Correlation-Id	"Always set"
// @Header			409					{string}	X-Trace-Id			"Always set"
// @Header			409					{string}	X-Request-Id		"Always set"
// @Header			409					{string}	X-Correlation-Id	"Always set"
// @Header			500					{string}	X-Trace-Id			"Always set"
// @Header			500					{string}	X-Request-Id		"Always set"
// @Header			500					{string}	X-Correlation-Id	"Always set"
// @Security		PermissionAuth
// @Router			/api/v1/repayment-batches/{id}/retry [post]
func (rs *resource) Retry(c *gin.Context) {
	id, auth, ok := input(c)
	if !ok {
		return
	}
	key, ok := repaymentKey(c)
	if !ok {
		return
	}
	var request retryRequest
	if !serdser.Bind(c, &request, binding.JSON) {
		return
	}
	result, err := rs.uc.RetryForCustomer(c.Request.Context(), auth.SubjectID.AsExternalSubjectID(),
		id, key, repaymentbatchuc.SepRetrySelection{
			SelectionID: request.SelectionID, Mode: request.Mode,
			DisclosureVersion: request.DisclosureVersion, Confirmed: request.Confirmed,
		}, rs.urls)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusAccepted, "REPAYMENT_BATCH_RETRY_REQUESTED",
		serdser.SuccessMessageRepaymentBatchRetryRequested, toStartResponse(id, result))
}
