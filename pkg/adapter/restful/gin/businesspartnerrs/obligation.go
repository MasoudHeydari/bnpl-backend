package businesspartnerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

// adminListObligations handles GET /api/v1/admin/business/partners/{id}/obligations.
//
//	@Summary		List business partner obligations (admin)
//	@Description	Returns the contracts a business partner historically stood behind, newest first, with their unpaid installments. Contracts of terminated memberships and expired guarantees are included. An empty list is HTTP 200, not 404.
//	@Description	Requires bnpl:businesspartners:read:any.
//	@Tags			Business Partners Admin
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			limit	query	int	false	"Page size, 1 to 99 (default 10)"	minimum(1) maximum(99)
//	@Param			after_id	query	string	false	"Keyset cursor: last contract_id from the previous page"	format(uuid)
//	@Param			after_created_at	query	string	false	"Keyset cursor: last contract_created_at (RFC3339Nano) from the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:businesspartners:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ObligationListSuccessSchema	"Obligations listed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/business/partners/{id}/obligations [get]
func (rs *resource) adminListObligations(c *gin.Context) {
	rs.listObligations(c, businesspartnerobligationuc.PlatformAccess)
}

// partnerListObligations handles GET /api/v1/business/partners/{id}/obligations.
//
//	@Summary		List my business partner obligations
//	@Description	Returns the contracts the business partner historically stood behind, newest first, with their unpaid installments. Contracts of terminated memberships and expired guarantees are included. An empty list is HTTP 200, not 404.
//	@Description	The caller must hold an approved, currently valid signing authority for the partner; otherwise the request is forbidden.
//	@Description	Requires bnpl:obligations:read:businesspartner.
//	@Tags			Business Partner Panel
//	@Produce		json
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
//	@Param			limit	query	int	false	"Page size, 1 to 99 (default 10)"	minimum(1) maximum(99)
//	@Param			after_id	query	string	false	"Keyset cursor: last contract_id from the previous page"	format(uuid)
//	@Param			after_created_at	query	string	false	"Keyset cursor: last contract_created_at (RFC3339Nano) from the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated operator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:obligations:read:businesspartner)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ObligationListSuccessSchema	"Obligations listed"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/business/partners/{id}/obligations [get]
func (rs *resource) partnerListObligations(c *gin.Context) {
	rs.listObligations(c, businesspartnerobligationuc.PartnerOperatorAccess)
}

func (rs *resource) listObligations(c *gin.Context, access businesspartnerobligationuc.Access) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return
	}

	actor, ok := subjectFromContext(c)
	if !ok {
		return
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return
	}

	fetch, limit := pagination.KeysetWindow(page)

	obligations, err := rs.obligationUC.List(c.Request.Context(), businesspartnerobligationuc.ListInput{
		BusinessPartnerID: partnerID,
		Access:            access,
		ActorSubjectID:    actor,
		Page:              fetch,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.SerKeyset(
		c,
		http.StatusOK,
		serdser.SuccessCodeBusinessPartnerObligationsRetrieved,
		serdser.SuccessMessageBusinessPartnerObligationsListed,
		pagination.NewKeysetPage(toObligationResponses(obligations), limit, obligationCursor),
	)
}

// payObligation handles POST /api/v1/business/partners/{id}/contracts/{contract_id}/installments/{installment_id}/pay.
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
//	@Param			id	path	string	true	"Business partner UUID"	format(uuid)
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
//	@Router			/api/v1/business/partners/{id}/contracts/{contract_id}/installments/{installment_id}/pay [post]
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
