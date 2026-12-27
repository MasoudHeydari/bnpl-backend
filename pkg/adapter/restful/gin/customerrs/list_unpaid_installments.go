package customerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// List handles GET /api/v1/installments.
//
//	@Summary		List unpaid installments
//	@Description	Returns unpaid BNPL installments owned by the authenticated customer across contracts.
//	@Description	x-auth-subject-id is the stable Identity Service subject ID (customer_profiles.external_subject_id). Do not send customer identity in path or query.
//	@Description	Only installments with status scheduled, due, or overdue and an attached contract_id are returned.
//	@Description	Nearest due date first (due_at ASC, id ASC). Empty list is 200, not 404.
//	@Description	data.repayment is the customer-wide repayment position and is never scoped to the current page.
//	@Description	data.repayment.next_payable is the server-selected single installment the customer may pay next.
//	@Description	total_amount_minor is an integer minor-unit monetary value in the response currency.
//	@Description	Keyset pagination via limit, after_id, and after_due_at.
//	@Tags			Installments
//	@Produce		json
//	@Param			x-auth-subject-id	header		string								true	"Stable authenticated subject identifier issued by Identity Service (customer_profiles.external_subject_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string								true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string								true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string								true	"Comma-separated gateway permissions"																			example(bnpl:installments:read:self)
//	@Param			X-Trace-Id			header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			limit				query		int									false	"Page size (default 20, max 100)"						minimum(1)	maximum(100)
//	@Param			after_id			query		string								false	"Keyset cursor: last installment id from previous page"	format(uuid)
//	@Param			after_due_at		query		string								false	"Keyset cursor: last installment due_at (RFC3339Nano) from previous page"
//	@Param			order				query		string								false	"Sort order; always applied as asc for this endpoint"	Enums(asc,desc)
//	@Success		200					{object}	UnpaidInstallmentsListSuccessSchema	"Unpaid installments listed"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/installments [get]
func (rs *resource) ListUnpaidInstallments(c *gin.Context) {
	input, ok := toListUnpaidInstallmentsInput(c)
	if !ok {
		return
	}

	output, err := rs.customerAccount.ListUnpaidInstallments(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.SerKeysetData(
		c,
		http.StatusOK,
		serdser.SuccessCodeUnpaidInstallmentsListed,
		serdser.SuccessMessageUnpaidInstallmentsListed,
		toUnpaidInstallmentsListData(output),
		output.Page,
		len(output.Installments),
	)
}
