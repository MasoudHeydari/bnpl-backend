package paymentlinkrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// CreateCheckoutSession handles POST /api/v1/payment-links/{payment_link_token}/checkout-sessions.
//
//	@Summary		Create payment-link checkout session
//	@Description	Authenticated customer creates a Checkout Session bound to themselves. A Point link accepts an optional purchase description (maximum 512 characters); no plan is chosen during creation.
//	@Description	purchase_channel is frozen as payment_link. Customer identity is resolved from the verified subject; no mobile claim or checkout OTP.
//	@Tags			Payment Links
//	@Accept			json
//	@Produce		json
//	@Param			payment_link_token					path		string								true	"Public payment-link token"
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
//	@Router			/api/v1/payment-links/{payment_link_token}/checkout-sessions [post]
func (rs *resource) CreateCheckoutSession(c *gin.Context) {
	input, ok := toCreateCheckoutSessionInput(c)
	if !ok {
		return
	}

	link, err := rs.paymentLink.LoadUsableByPublicToken(c.Request.Context(), publicLinkToken(c))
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

func (rs *resource) createPointCheckout(
	c *gin.Context,
	input checkoutsessionuc.CreateFromPaymentLinkInput,
) (checkoutsessionuc.CreateFromPaymentLinkOutput, error) {
	mapped, err := toPointCreateInput(c, input)
	if err != nil {
		return checkoutsessionuc.CreateFromPaymentLinkOutput{}, err
	}
	return rs.pointCheckout.Create(c.Request.Context(), mapped)
}
