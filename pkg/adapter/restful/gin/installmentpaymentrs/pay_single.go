package installmentpaymentrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// PaySingle handles POST /api/v1/contracts/:contract_id/installments/:installment_id/pay.
//
//	@Summary		Pay one installment by Collection
//	@Description	Creates or replays a durable BNPL Collection for one installment. The optional redirect_url is only an observed current customer action; poll GET /api/v1/repayment-batches/{collection_id} for accounting state.
//	@Description	x-auth-subject-id is the stable Identity Service subject ID (customer_profiles.external_subject_id). Do not send customer_id or payment provider selection in the body.
//	@Description	Installments must be paid in sequence: only the earliest unpaid schedule installment for the contract may be paid.
//	@Description	Payment success is determined by authoritative backend processing, never by browser redirect alone. Requires Idempotency-Key.
//	@Description	Returns 202 for a durable Collection, including idempotent replay; payment is not confirmed by this response.
//	@Description	Public response never includes Financial Core payment identifiers.
//	@Tags			Payments
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string								true	"Stable authenticated subject identifier issued by Identity Service (customer_profiles.external_subject_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string								true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string								true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string								true	"Comma-separated gateway permissions"																			example(bnpl:payments:start:self)
//	@Param			Idempotency-Key		header		string								true	"Client idempotency token (max 256 characters)"
//	@Param			X-Trace-Id			header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			contract_id			path		string								true	"Contract ID"		Format(uuid)
//	@Param			installment_id		path		string								true	"Installment ID"	Format(uuid)
//	@Param			body				body		CreatePaymentAttemptRequestSchema	true	"Installment payment request"
//	@Success		202					{object}	SingleCollectionSuccessSchema	"Collection accepted"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			202					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			202					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			202					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/contracts/{contract_id}/installments/{installment_id}/pay [post]
func (rs *resource) PaySingle(c *gin.Context) {
	input, ok := toCreatePaymentAttemptInput(c)
	if !ok {
		return
	}
	view, err := rs.uc.PaySingleForCustomer(c.Request.Context(), input.Subject, input.ContractID,
		input.InstallmentID, input.Channel, input.IdempotencyKey, rs.providerCode, rs.urls)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusAccepted, "REPAYMENT_COLLECTION_ACCEPTED",
		serdser.SuccessMessageRepaymentBatchCreated, toCollectionResponse(input, view))
}
