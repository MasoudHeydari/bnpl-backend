package repaymentbatchrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

// @Summary		Retry customer payment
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
// @Param			payment_id					path		string	true	"BNPL logical payment UUID"	Format(uuid)
// @Param			Idempotency-Key		header		string	true	"Idempotency token"
// @Param			body					body	RetryPaymentRequestSchema	false	"Customer SEP retry consent"
// @Success		202					{object}	PaymentSuccessSchema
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
// @Router			/api/v1/payments/{payment_id}/retry [post]
func (rs *resource) Retry(c *gin.Context) {
	id, auth, ok := input(c)
	if !ok {
		return
	}
	key, ok := repaymentKey(c)
	if !ok {
		return
	}
	subject := auth.SubjectID.AsExternalSubjectID()
	if c.Request.ContentLength == 0 {
		if _, err := rs.uc.RetryInitialForCustomer(c.Request.Context(), subject, id, key); err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				checkoutInput := toLogicalCheckoutPaymentInput(id, auth)
				err = rs.checkout.RequireLogicalPaymentConfirmation(c.Request.Context(), checkoutInput)
			}
			serdser.SerErr(c, err)
			return
		}
	} else {
		selection, ok := toSepRetrySelection(c)
		if !ok {
			return
		}
		if _, err := rs.uc.RetryPaymentForCustomer(c.Request.Context(), subject, id, key, selection); err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				checkoutInput := toLogicalCheckoutPaymentInput(id, auth)
				err = rs.checkout.RequireLogicalPaymentConfirmation(c.Request.Context(), checkoutInput)
			}
			serdser.SerErr(c, err)
			return
		}
	}
	view, err := rs.uc.GetForCustomer(c.Request.Context(), subject, id)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusAccepted, "REPAYMENT_BATCH_RETRY_REQUESTED",
		serdser.SuccessMessageRepaymentBatchRetryRequested, toCustomerPaymentResponse(c.Request.Context(), view))
}
