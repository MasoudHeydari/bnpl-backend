package customerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// publicPaymentStatus is the user-facing finalized payment status.
type publicPaymentStatus string

const (
	publicStatusSucceeded publicPaymentStatus = "succeeded"
	publicStatusFailed    publicPaymentStatus = "failed"
	publicStatusCanceled  publicPaymentStatus = "canceled"
)

// publicPaymentPurpose is the user-facing payment purpose.
type publicPaymentPurpose string

const (
	publicPurposeFirstInstallment publicPaymentPurpose = "first_installment"
	publicPurposeInstallment      publicPaymentPurpose = "installment"
)

// List handles GET /api/v1/payments.
//
//	@Summary		List installment payment history
//	@Description	Returns finalized installment payment attempts owned by the authenticated customer.
//	@Description	x-auth-subject-id is the stable Identity Service subject ID (customer_profiles.external_subject_id). Do not send customer identity in path or query.
//	@Description	Only payment attempts in states succeeded, failed, or canceled are returned.
//	@Description	In-progress and operational states (created, submitted, reconciliation_required, manual_review_required) are excluded and never mapped to another public status.
//	@Description	Includes purposes checkout_first_installment (first_installment) and installment_repayment (installment).
//	@Description	Multiple finalized attempts for the same installment remain visible as separate rows.
//	@Description	Newest attempts first (created_at DESC, id DESC). Empty list is 200, not 404.
//	@Description	amount_minor is an integer minor-unit monetary value in the response currency.
//	@Description	completed_at is state-specific when present: succeeded uses applied_at, failed uses failed_at, canceled uses canceled_at; otherwise null.
//	@Description	Raw provider, reconciliation, and gateway failure details are not exposed.
//	@Description	Keyset pagination via limit, after_id, and after_created_at.
//	@Tags			Installment Payments
//	@Produce		json
//	@Param			x-auth-subject-id	header		string						true	"Stable authenticated subject identifier issued by Identity Service (customer_profiles.external_subject_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string						true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string						true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string						true	"Comma-separated gateway permissions"																			example(bnpl:payments:read:self)
//	@Param			X-Trace-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			limit				query		int							false	"Page size (default 20, max 100)"					minimum(1)	maximum(100)
//	@Param			after_id			query		string						false	"Keyset cursor: last payment id from previous page"	format(uuid)
//	@Param			after_created_at	query		string						false	"Keyset cursor: last payment created_at (RFC3339Nano) from previous page"
//	@Param			order				query		string						false	"Sort order; always applied as desc for this endpoint"	Enums(asc,desc)
//	@Success		200					{object}	PaymentsListSuccessSchema	"Installment payment history listed"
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
//	@Router			/api/v1/payments [get]
func (rs *resource) ListPayments(c *gin.Context) {
	input, ok := toListPaymentsInput(c)
	if !ok {
		return
	}

	output, err := rs.customerAccount.ListPayments(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	page, mapErr := toPaymentsKeysetPage(output)
	if mapErr != nil {
		serdser.SerErr(c, mapErr)
		return
	}

	serdser.SerKeyset(
		c,
		http.StatusOK,
		serdser.SuccessCodeInstallmentPaymentsListed,
		serdser.SuccessMessageInstallmentPaymentHistoryListed,
		page,
	)
}
