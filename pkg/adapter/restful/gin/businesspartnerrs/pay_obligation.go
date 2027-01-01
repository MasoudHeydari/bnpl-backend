package businesspartnerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

// payObligation handles POST /api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay.
//
//	@Summary		Pay an obligation as business partner
//	@Description	Starts an installment repayment where the business partner is the payer, the contract customer stays the debtor, and the authenticated operator is recorded as the actor.
//	@Description	The contract must be historically linked to the partner. A terminated membership or an expired guarantee does not block paying prior obligations, and paying never reactivates expired credit.
//	@Description	The caller must hold an approved, currently valid signing authority for the partner. Installments are paid in sequence. Requires Idempotency-Key.
//	@Description	Returns 202 when newly queued and 200 on idempotent replay. Until Financial Core accepts a business partner payer, the attempt is recorded and the request fails with 503 error.financial_core_business_partner_payer_not_ready; nothing is charged and the attempt expires on its own.
//	@Description	Requires bnpl:payments:start:businesspartner.
//	@Tags			Business Partner Panel
//	@Accept			json
//	@Produce		json
//	@Param			business_partner_id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			contract_id	path	string	true	"Contract UUID"	format(uuid)
//	@Param			installment_id	path	string	true	"Installment UUID"	format(uuid)
//	@Param			body	body	PayObligationRequestSchema	true	"Payment attempt request"
//	@Param			Idempotency-Key	header	string	true	"Client idempotency token (max 256 characters)"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated operator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:payments:start:businesspartner)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		202	{object}	PayObligationSuccessSchema	"Payment attempt queued"
//	@Success		200	{object}	PayObligationSuccessSchema	"Idempotent replay of an existing payment attempt"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		202	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		202	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		202	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay [post]
func (rs *resource) payObligation(c *gin.Context) {
	input, ok := toPayObligationInput(c)
	if !ok {
		return
	}

	output, err := rs.obligationUC.Pay(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	status := http.StatusAccepted
	message := serdser.SuccessMessageInstallmentPaymentAttemptQueued

	if output.Result == installmentrepaymentuc.CreatePaymentAttemptResultAlreadyExists {
		status = http.StatusOK
		message = serdser.SuccessMessageInstallmentPaymentAttemptAlreadyExists
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodePaymentIntentCreated,
		message,
		toPayObligationResponse(output),
	)
}
