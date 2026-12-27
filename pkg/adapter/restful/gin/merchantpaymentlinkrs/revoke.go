package merchantpaymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// Revoke handles POST /api/v1/merchant/payment/links/{id}/revoke.
//
//	@Summary		Revoke merchant payment link chain
//	@Description	Revokes the active/retiring root versions. A retry returns the original revocation IDs and time.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	RevokeSuccessSchema		"Payment link chain revoked"
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment/links/{id}/revoke [post]
func (rs *resource) Revoke(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.Revoke(c.Request.Context(), merchantpaymentlinkuc.RevokeInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPaymentLinkRevoked,
		serdser.SuccessMessageMerchantPaymentLinkRevoked,
		revokeResponse{
			RootLinkID: output.RootLinkID,
			RevokedIDs: output.RevokedIDs,
			RevokedAt:  output.RevokedAt,
		},
	)
}
