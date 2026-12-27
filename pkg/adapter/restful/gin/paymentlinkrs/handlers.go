package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// ResolvePublic handles GET /api/v1/payment/links/{token}.
//
//	@Summary		Resolve public payment link
//	@Description	Returns merchant/presence display info for a usable payment link token.
//	@Description	No customer credit facts. Only published links resolve; preview_only is false. Publication does not guarantee purchase eligibility or financial readiness. Active and retiring-within-grace tokens resolve; revoked/expired return 404.
//	@Tags			Payment Links
//	@Produce		json
//	@Param			token				path		string						true	"Public payment-link token"
//	@Param			X-Trace-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200					{object}	ResolvePublicSuccessSchema	"Payment link resolved"
//	@Failure		400					{object}	serdser.ErrorResponse
//	@Failure		404					{object}	serdser.ErrorResponse
//	@Failure		429					{object}	serdser.ErrorResponse
//	@Failure		500					{object}	serdser.ErrorResponse
//	@Failure		503					{object}	serdser.ErrorResponse
//	@Header			200					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			429					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			429					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			429					{integer}	Retry-After		"Seconds until another attempt"
//	@Header			429					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			503					{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Router			/api/v1/payment/links/{token} [get]
func (rs *resource) ResolvePublic(c *gin.Context) {
	input, ok := toResolvePublicInput(c, rs)
	if !ok {
		return
	}

	resolve := rs.resolvePointAware
	if resolve == nil {
		resolve = rs.paymentLink.ResolvePublic
	}

	output, err := resolve(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkResolved,
		serdser.SuccessMessagePaymentLinkResolved,
		toResolvePublicResponse(output),
	)
}

// CreateCheckoutSession handles POST /api/v1/payment/links/{token}/checkout/sessions.
//
//	@Summary		Create payment-link checkout session
//	@Description	Authenticated customer creates a Checkout Session bound to themselves.
//	@Description	purchase_channel is frozen as payment_link. Customer identity is resolved from the verified subject; no mobile claim or checkout OTP.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			token					path		string								true	"Public payment-link token"
//	@Param			x-auth-subject-id		header		string								true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string								true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string								true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string								true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			Idempotency-Key			header		string								true	"Trimmed 1–256 byte idempotency key scoped to this customer and logical link"
//	@Param			X-Trace-Id				header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string								false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body					body		createCheckoutSessionRequest		true	"Requested purchase amount"
//	@Success		201						{object}	CreateCheckoutSessionSuccessSchema	"Checkout session created"
//	@Success		200						{object}	CreateCheckoutSessionSuccessSchema	"Exact idempotent replay"
//	@Failure		400						{object}	serdser.ErrorResponse
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		409						{object}	serdser.ErrorResponse	"Incompatible amount, currency, or source version under the same key"
//	@Failure		422						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			201						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			201						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			201						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			409						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			409						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			409						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment/links/{token}/checkout/sessions [post]
func (rs *resource) CreateCheckoutSession(c *gin.Context) {
	input, ok := toCreateCheckoutSessionInput(c)
	if !ok {
		return
	}

	link, err := rs.paymentLink.LoadUsableByPublicToken(c.Request.Context(), c.Param("token"))
	var output checkoutsessionuc.CreateFromPaymentLinkOutput
	if err == nil {
		input.Link = link
		output, err = rs.checkoutSession.CreateFromPaymentLink(c.Request.Context(), input)
	} else if rs.pointCheckout != nil && cerr.IsCode(err, cerr.CodeResourceNotFound) {
		output, err = rs.createPointCheckout(c, input)
	}

	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	status := http.StatusCreated
	if output.Result == checkoutsessionuc.CreateResultAlreadyExists {
		status = http.StatusOK
	}

	response := toCreateCheckoutSessionResponse(output)

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodePaymentLinkCheckoutSessionCreated,
		serdser.SuccessMessagePaymentLinkCheckoutSessionCreated,
		response,
	)
}

// GetCheckoutSession handles GET .../checkout/sessions/{session_token}.
//
//	@Summary		Get payment-link checkout session
//	@Description	JWT customer loads their checkout, credit options and any frozen Offer terms. No OTP.
//	@Tags			Payment Links
//	@Produce		json
//	@Param			token					path		string							true	"Public payment-link token"
//	@Param			session_token			path		string							true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string							true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string							true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string							true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string							true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:read:self)
//	@Param			X-Trace-Id				header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string							false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200						{object}	GetCheckoutSessionSuccessSchema	"Checkout session retrieved"
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment/links/{token}/checkout/sessions/{session_token} [get]
func (rs *resource) GetCheckoutSession(c *gin.Context) {
	if rs.tryGetPointCheckout(c) {
		return
	}

	input, ok := toGetCheckoutSessionInput(c, rs)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.GetPaymentLinkSession(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSessionRetrieved,
		serdser.SuccessMessagePaymentLinkCheckoutSessionRetrieved,
		toGetCheckoutSessionResponse(c.Request.Context(), output),
	)
}

// SelectSelection handles PUT .../checkout/sessions/{session_token}/selection.
//
//	@Summary		Select payment-link credit kind
//	@Description	JWT customer selects a credit kind and receives the actual approved Offer or safe denial. No OTP.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			token					path		string						true	"Public payment-link token"
//	@Param			session_token			path		string						true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string						true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string						true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string						true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string						true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			X-Trace-Id				header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string						false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			body					body		selectSelectionRequest		true	"Credit-kind selection"
//	@Success		200						{object}	SelectSelectionSuccessSchema	"Selection updated"
//	@Failure		400						{object}	serdser.ErrorResponse
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		422						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment/links/{token}/checkout/sessions/{session_token}/selection [put]
func (rs *resource) SelectSelection(c *gin.Context) {
	if rs.trySelectPointCheckout(c) {
		return
	}

	input, ok := toSelectSelectionInput(c, rs)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.SelectPaymentLinkSelection(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSelectionUpdated,
		serdser.SuccessMessagePaymentLinkCheckoutSelectionUpdated,
		toSelectSelectionResponse(c.Request.Context(), output),
	)
}

// Confirm handles POST .../checkout/sessions/{session_token}/confirm.
//
//	@Summary		Confirm payment-link checkout
//	@Description	JWT customer confirms the selected evaluation generation without OTP. Point checkout requests also require a stable Idempotency-Key. Reconfirmation returns the updated Offer and no payment continuation.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			token					path		string					true	"Public payment-link token"
//	@Param			session_token			path		string					true	"Checkout session public token (cs_...)"
//	@Param			x-auth-subject-id		header		string					true	"Authenticated Identity Service subject UUID"	format(uuid)
//	@Param			x-auth-tenant-id		header		string					true	"Authenticated tenant UUID"					format(uuid)
//	@Param			x-auth-context-id		header		string					true	"Authenticated business-context UUID"		format(uuid)
//	@Param			x-auth-permissions		header		string					true	"Comma-separated gateway permissions"		example(bnpl:checkoutsessions:start:self)
//	@Param			X-Trace-Id				header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id			header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id		header		string					false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			Idempotency-Key		header	string	true	"Stable buyer command key; network replay keeps the same key; new explicit retry uses a new key and retry_payment_token"
//	@Param			body					body		confirmRequest			true	"Confirm payload"
//	@Success		200						{object}	ConfirmSuccessSchema	"Checkout confirmed"
//	@Failure		400						{object}	serdser.ErrorResponse
//	@Failure		401						{object}	serdser.ErrorResponse
//	@Failure		403						{object}	serdser.ErrorResponse
//	@Failure		404						{object}	serdser.ErrorResponse
//	@Failure		422						{object}	serdser.ErrorResponse
//	@Failure		500						{object}	serdser.ErrorResponse
//	@Header			200						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			200						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			400						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			401						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			403						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			404						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			422						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Trace-Id			"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Request-Id		"Always set: reuse inbound value or generate"
//	@Header			500						{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/payment/links/{token}/checkout/sessions/{session_token}/confirm [post]
func (rs *resource) Confirm(c *gin.Context) {
	if rs.tryConfirmPointCheckout(c) {
		return
	}

	input, ok := toConfirmInput(c, rs)
	if !ok {
		return
	}

	output, err := rs.checkoutSession.ConfirmPaymentLink(c.Request.Context(), input)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutConfirmed,
		serdser.SuccessMessagePaymentLinkCheckoutConfirmed,
		toConfirmResponse(c.Request.Context(), output),
	)
}
