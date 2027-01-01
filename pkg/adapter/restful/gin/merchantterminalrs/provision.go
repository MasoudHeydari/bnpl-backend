package merchantterminalrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Provision handles POST /api/v1/merchant/outlets/{external_outlet_id}/terminal.
//
//	@Summary		Provision partner terminal for the authenticated merchant
//	@Description	Creates the partner terminal for the selected outlet together with its first API key.
//	@Description	x-auth-subject-id identifies the Identity Service actor. The target merchant comes from the trusted Merchant Workspace.
//	@Description	The JSON body must explicitly select purchase_channel online or pos. No channel is inferred or defaulted; payment_link does not use a terminal.
//	@Description	Requires bnpl:merchantterminals:manage:merchant together with the standard gateway tenant and context headers.
//	@Description	ALL_OUTLETS and SELECTED_OUTLETS grants may call this endpoint when external_outlet_id resolves to an outlet inside the granted scope.
//	@Description	Show-once: the plaintext api_key is returned only by this issuance response and by an idempotent replay of the same Idempotency-Key within the configured replay window.
//	@Description	It is never exposed by read APIs (GET) because BNPL persists only a keyed hash. Store it securely immediately.
//	@Description	An exact retry for the same outlet, key, and channel returns the same terminal and API key within the replay window. Reusing the key with a different channel conflicts.
//	@Description	This endpoint issues credentials to the merchant; it does not accept a partner API key and does not take external_merchant_id from the path.
//	@Tags			Merchant Terminals
//	@Accept			json
//	@Produce		json
//	@Param			external_outlet_id			path		string				true	"External outlet identifier"																									format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Authenticated actor UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantterminals:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token (max 128 characters); retries with the same key return the same API key"
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		ProvisionRequestSchema	true	"Terminal purchase channel"
//	@Success		201					{object}	ProvisionSuccessSchema	"Terminal provisioned"
//	@Success		200					{object}	ProvisionSuccessSchema	"Idempotent replay of an earlier provisioning"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			201					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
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
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/outlets/{external_outlet_id}/terminal [post]
func (rs *resource) Provision(c *gin.Context) {
	input, ok := toProvisionInput(c)
	if !ok {
		return
	}

	output, err := rs.merchantTerminal.Provision(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	status := http.StatusCreated
	if output.Replayed {
		status = http.StatusOK
	}

	c.Header("Cache-Control", cacheControlNoStore)

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantTerminalProvisioned,
		serdser.SuccessMessageMerchantTerminalProvisioned,
		toProvisionResponse(output),
	)
}
