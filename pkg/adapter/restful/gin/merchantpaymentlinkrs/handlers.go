package merchantpaymentlinkrs

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// Create handles POST /api/v1/merchant/payment/links.
//
//	@Summary		Create merchant payment link
//	@Description	Creates a payment link for either an authorized Outlet, or an exact active Acceptance Point when outlet-free checkout is available.
//	@Description	Merchant and ownership come from the trusted workspace, not the actor subject or request body. For Point supply point_id and expected_activation_revision and omit external_outlet_id. Point requires ALL_OUTLETS scope. A published Point link is not a preview; financial confirmation separately checks current eligibility and readiness.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant. No terminal/API key; public_token is show-once.
//	@Description	Idempotent per merchant and Idempotency-Key within the replay window; authorization and readiness are rechecked. Outlet rotate/revoke/history routes do not govern Point publication.
//	@Tags			Merchant Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			x-auth-subject-id	header		string					true	"Authenticated Identity Service actor UUID; merchant ownership comes from the trusted workspace"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token; retries with the same key return the same public_token"
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		CreateRequestSchema		true	"Exactly one binding: external_outlet_id, or point_id and expected_activation_revision"
//	@Success		201					{object}	CreateSuccessSchema		"Payment link created"
//	@Success		200					{object}	CreateSuccessSchema		"Idempotent replay"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		409					{object}	serdser.ErrorResponse
//	@Failure		422					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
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
//	@Header			503	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header			503	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header			503	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/merchant/payment/links [post]
func (rs *resource) Create(c *gin.Context) {
	input, ok := toCreateInput(c)
	if !ok {
		return
	}

	if input.point != nil {
		rs.createPoint(c, *input.point)
		return
	}

	output, err := rs.paymentLink.Create(c.Request.Context(), input.outlet)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	sendCreatedLink(c, createResponse{
		LinkID: output.LinkID, RootLinkID: output.RootLinkID,
		ExternalMerchantID: output.ExternalMerchantID, ExternalOutletID: &output.ExternalOutletID,
		PurchaseChannel: output.PurchaseChannel, Version: output.Version, Status: output.Status,
		PublicToken: output.PublicToken, ValidFrom: output.ValidFrom, ExpiresAt: output.ExpiresAt, Replayed: output.Replayed,
	})
}

func (rs *resource) createPoint(c *gin.Context, input merchantpaymentlinkuc.IssuePointLinkInput) {
	const op = "merchantpaymentlinkrs.resource.createPoint"

	if rs.issuePointLink == nil {
		serdser.SerErr(c, cerr.NewPublic(
			cerr.CodeServiceUnavailable,
			"error.point_payment_link_checkout_not_ready",
			fmt.Errorf("%s: Point payment-link publication is not configured", op),
			cerr.Details{},
		))
		return
	}

	output, err := rs.issuePointLink(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	point := output.Publication.Scope.AcceptancePointID
	link := output.Publication.Link
	sendCreatedLink(c, createResponse{
		LinkID: link.ID, RootLinkID: link.RootLinkID,
		ExternalMerchantID: output.Publication.Scope.ExternalMerchantID, PointID: &point,
		ActivationRevision: output.Publication.ActivationRevision, PurchaseChannel: model.PaymentLinkPurchaseChannel,
		Version: link.Version, Status: link.Status, PublicToken: output.PublicToken,
		ValidFrom: output.Publication.ValidFrom, ExpiresAt: output.TokenReplayableUntil, Replayed: output.Replayed,
	})
}

func sendCreatedLink(c *gin.Context, response createResponse) {
	c.Header("Cache-Control", cacheControlNoStore)
	status := http.StatusCreated
	if response.Replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantPaymentLinkCreated,
		serdser.SuccessMessageMerchantPaymentLinkCreated,
		response,
	)
}

// List handles GET /api/v1/merchant/payment/links.
//
//	@Summary		List merchant payment links
//	@Description	Returns current payment-link versions for authorized outlets only. Empty scope or empty list returns 200 with no items.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant. Never returns public_token plaintext.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			x-auth-subject-id	header		string				true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string				true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string				true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string				true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	ListSuccessSchema	"Payment links listed"
//	@Failure		401					{object}	serdser.ErrorResponse
//	@Failure		403					{object}	serdser.ErrorResponse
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
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/payment/links [get]
func (rs *resource) List(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	var pointID *model.MerchantAcceptancePointID
	if raw := strings.TrimSpace(c.Query("point_id")); raw != "" {
		parsed, parseErr := model.ParseMerchantAcceptancePointID(raw)
		if parseErr != nil {
			serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("invalid point_id: %w", parseErr)))
			return
		}

		pointID = &parsed
	}

	output, err := rs.paymentLink.List(c.Request.Context(), merchantpaymentlinkuc.ListInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		PointID:            pointID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	items := make([]linkResponse, 0, len(output.Items))
	for _, item := range output.Items {
		items = append(items, toLinkResponse(item))
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPaymentLinksListed,
		serdser.SuccessMessageMerchantPaymentLinksListed,
		items,
	)
}

// Get handles GET /api/v1/merchant/payment/links/{id}.
//
//	@Summary		Get merchant payment link
//	@Description	Returns one payment-link version owned by the authenticated merchant. Never returns public_token plaintext.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			id					path		string				true	"Payment link id"																									format(uuid)
//	@Param			x-auth-subject-id	header		string				true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string				true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string				true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string				true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string				false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	GetSuccessSchema	"Payment link returned"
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
//	@Router			/api/v1/merchant/payment/links/{id} [get]
func (rs *resource) Get(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.Get(c.Request.Context(), merchantpaymentlinkuc.GetInput{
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
		serdser.SuccessCodeMerchantPaymentLinkRetrieved,
		serdser.SuccessMessageMerchantPaymentLinkReturned,
		toLinkResponse(output.Link),
	)
}

// Rotate handles POST /api/v1/merchant/payment/links/{id}/rotate.
//
//	@Summary		Rotate merchant payment link token
//	@Description	Issues a new public_token version; previous active version becomes retiring for the grace window.
//	@Description	Show-once public_token. Idempotent per logical link and Idempotency-Key; grace mismatch on same key is 409.
//	@Description	Requires bnpl:merchantpaymentlinks:manage:merchant.
//	@Tags			Merchant Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:manage:merchant)
//	@Param			Idempotency-Key		header		string					true	"Idempotency token; retries with the same key return the same public_token"
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body				body		RotateRequestSchema		false	"Optional grace_period_seconds (default from config)"
//	@Success		201					{object}	RotateSuccessSchema		"Payment link rotated"
//	@Success		200					{object}	RotateSuccessSchema		"Idempotent replay"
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
//	@Router			/api/v1/merchant/payment/links/{id}/rotate [post]
func (rs *resource) Rotate(c *gin.Context) {
	input, ok := toRotateInput(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.Rotate(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	c.Header("Cache-Control", cacheControlNoStore)

	status := http.StatusCreated
	if output.Replayed {
		status = http.StatusOK
	}

	var retiring *retiringLinkResponse
	if output.Retiring != nil {
		retiring = &retiringLinkResponse{
			LinkID:     output.Retiring.LinkID,
			Version:    output.Retiring.Version,
			ValidUntil: output.Retiring.ValidUntil,
		}
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantPaymentLinkRotated,
		serdser.SuccessMessageMerchantPaymentLinkRotated,
		rotateResponse{
			PreviewOnly:        output.PreviewOnly,
			PointID:            output.PointID,
			ActivationRevision: output.ActivationRevision,
			LinkID:             output.LinkID,
			RootLinkID:         output.RootLinkID,
			ExternalMerchantID: output.ExternalMerchantID,
			Version:            output.Version,
			Status:             output.Status,
			PublicToken:        output.PublicToken,
			ValidFrom:          output.ValidFrom,
			Retiring:           retiring,
			ExpiresAt:          output.ExpiresAt,
			Replayed:           output.Replayed,
		},
	)
}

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

// History handles GET /api/v1/merchant/payment/links/{id}/history.
//
//	@Summary		List merchant payment link history
//	@Description	Returns version history for the payment-link root chain. Empty list is 200 when history is empty.
//	@Description	Requires bnpl:merchantpaymentlinks:read:merchant. Never returns public_token plaintext.
//	@Tags			Merchant Payment Links
//	@Produce		json
//	@Param			id					path		string					true	"Payment link id (any version in the root chain)"																	format(uuid)
//	@Param			x-auth-subject-id	header		string					true	"Stable authenticated subject identifier issued by Identity Service (merchant_profiles.external_merchant_id)"	format(uuid)
//	@Param			x-auth-tenant-id	header		string					true	"Authenticated tenant UUID"																						format(uuid)
//	@Param			x-auth-context-id	header		string					true	"Authenticated business-context UUID"																			format(uuid)
//	@Param			x-auth-permissions	header		string					true	"Comma-separated gateway permissions"																			example(bnpl:merchantpaymentlinks:read:merchant)
//	@Param			X-Trace-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	HistorySuccessSchema	"Payment link history listed"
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
//	@Router			/api/v1/merchant/payment/links/{id}/history [get]
func (rs *resource) History(c *gin.Context) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return
	}

	output, err := rs.paymentLink.History(c.Request.Context(), merchantpaymentlinkuc.HistoryInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	items := make([]linkResponse, 0, len(output.Items))
	for _, item := range output.Items {
		items = append(items, toLinkResponse(item))
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPaymentLinkHistoryListed,
		serdser.SuccessMessageMerchantPaymentLinkHistoryListed,
		items,
	)
}
