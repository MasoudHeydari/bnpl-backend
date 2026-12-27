package merchantsettlementrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// AdminGetCommission handles GET /api/v1/admin/contracts/{contract_id}/merchant-commission.
//
//	@Summary		Get merchant commission of a contract (admin)
//	@Description	Returns the assessed BNPL merchant commission snapshot of a contract, including policy identity and evidence metadata.
//	@Description	Requires bnpl:merchantcommissions:read:any.
//	@Description	An unknown contract is CONTRACT_NOT_FOUND (404). A valid contract without an assessed commission (for example while assessment is disabled) is RESOURCE_NOT_FOUND (404).
//	@Tags			Merchant Commission Admin
//	@Produce		json
//	@Param			contract_id	path	string	true	"Contract UUID"	format(uuid)
//	@Param			x-auth-subject-id	header		string	true	"Authenticated subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header		string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header		string	true	"Comma-separated gateway permissions"	example(bnpl:merchantcommissions:read:any)
//	@Param			X-Trace-Id			header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	AdminCommissionSuccessSchema	"Merchant commission returned"
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/contracts/{contract_id}/merchant-commission [get]
func (rs *resource) AdminGetCommission(c *gin.Context) {
	contractID, ok := parseContractID(c)
	if !ok {
		return
	}

	output, err := rs.reader.GetCommissionByContractID(c.Request.Context(), contractID)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantCommissionRetrieved,
		serdser.SuccessMessageMerchantCommissionReturned,
		toAdminCommissionResponse(output),
	)
}
