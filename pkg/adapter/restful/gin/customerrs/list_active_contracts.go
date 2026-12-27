package customerrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// List handles GET /api/v1/contracts.
//
//	@Summary		List current contracts
//	@Description	Returns active or canceling BNPL contracts (purchased orders) owned by the authenticated customer.
//	@Description	x-auth-subject-id is the stable Identity Service subject ID (customer_profiles.external_subject_id). Contracts with status=active or canceling are returned.
//	@Description	Newest contracts first (created_at DESC, id DESC). Empty list is 200, not 404.
//	@Description	requested_amount_minor is the persisted total order/purchase price.
//	@Description	Keyset pagination via limit, after_id, and after_created_at.
//	@Tags			Contracts
//	@Produce		json
//	@Param			x-auth-subject-id	header		string								true	"Stable authenticated subject identifier issued by Identity Service (customer_profiles.external_subject_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string								true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string								true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string								true	"Comma-separated gateway permissions"																			example(bnpl:contracts:read:self)
//	@Param			X-Trace-Id			header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			limit				query		int									false	"Page size (default 20, max 100)"						minimum(1)	maximum(100)
//	@Param			after_id			query		string								false	"Keyset cursor: last contract id from previous page"	format(uuid)
//	@Param			after_created_at	query		string								false	"Keyset cursor: last contract created_at (RFC3339Nano) from previous page"
//	@Param			order				query		string								false	"Sort order; always applied as desc for this endpoint"	Enums(asc,desc)
//	@Success		200					{object}	ActiveContractsListSuccessSchema	"Current contracts listed"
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
//	@Router			/api/v1/contracts [get]
func (rs *resource) ListActiveContracts(c *gin.Context) {
	input, ok := toListActiveContractsInput(c)
	if !ok {
		return
	}

	output, err := rs.customerAccount.ListActiveContracts(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.SerKeyset(
		c,
		http.StatusOK,
		serdser.SuccessCodeActiveContractsListed,
		serdser.SuccessMessageActiveContractsListed,
		toActiveContractsKeysetPage(output),
	)
}

func financingPlanFromContract(plan model.FinancingPlanPresentation) *financingPlanResponse {
	if plan.Code == "" {
		return nil
	}

	out := &financingPlanResponse{
		Code:             plan.Code,
		InstallmentCount: plan.InstallmentCount,
		Version:          plan.Version,
	}
	if plan.Version > 0 {
		out.InitialPaymentRequired = &plan.InitialPaymentRequired
	}

	return out
}
