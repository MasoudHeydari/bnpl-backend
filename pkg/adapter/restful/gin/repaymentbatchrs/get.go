package repaymentbatchrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

//	@Summary		Get customer payment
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
//	@Param			payment_id					path		string	true	"BNPL logical payment UUID"	Format(uuid)
//	@Success		200					{object}	PaymentSuccessSchema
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
//	@Router			/api/v1/payments/{payment_id} [get]
//
// Get reports BNPL's durable local status without exposing FC internal IDs.
// Optional current action and versioned retry disclosure are read from FC.
// A background reconciliation task independently refreshes durable accounting.
func (rs *resource) Get(c *gin.Context) {
	id, auth, ok := input(c)
	if !ok {
		return
	}

	view, err := rs.uc.GetForCustomer(c.Request.Context(), auth.SubjectID.AsExternalSubjectID(), id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		// One typed fallback for an owned checkout logical ID. This read
		// cannot grant checkout continuation, OTP or retry authority.
		checkoutInput := toLogicalCheckoutPaymentInput(id, auth)
		checkoutView, checkoutErr := rs.checkout.GetLogicalPaymentForCustomer(c.Request.Context(), checkoutInput)
		if checkoutErr != nil {
			serdser.SerErr(c, checkoutErr)
			return
		}
		serdser.Ser(c, http.StatusOK, "PAYMENT_RETRIEVED", serdser.SuccessMessagePaymentRetrieved, toLogicalCheckoutPaymentResponse(checkoutView))
		return
	}
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		"PAYMENT_RETRIEVED",
		serdser.SuccessMessagePaymentRetrieved,
		toCustomerPaymentResponse(c.Request.Context(), view),
	)
}
