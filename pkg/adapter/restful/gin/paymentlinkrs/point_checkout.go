package paymentlinkrs

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// PointBuyerSession identifies a checkout using the authenticated subject
// and opaque public tokens. No local ID or Point revision is trusted here.
type PointBuyerSession struct {
	Token             model.CheckoutSessionToken
	Subject           model.ExternalSubjectID
	LinkToken         string
	RetryPaymentToken string
}

// PointBuyerCheckout connects the same hosted routes to the disjoint set of
// explicitly published Point sessions. The default registration has no Point
// backend and preserves all Outlet behavior.
type PointBuyerCheckout interface {
	Create(context.Context, checkoutsessionuc.PointCheckoutFromLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error)
	Get(context.Context, PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	Select(context.Context, PointBuyerSession, model.CreditKind, int) (checkoutsessionuc.SelectSelectionOutput, error)
	Confirm(context.Context, PointBuyerSession, int, uuid.UUID) (checkoutsessionuc.ConfirmOutput, error)
	Cancel(context.Context, PointBuyerSession) (checkoutsessionuc.CancelOutput, error)
}

// checkoutCommand derives a stable scoped correlation UUID from the existing
// opaque 1–256 byte idempotency key. It is not a token or credential.
func checkoutCommand(namespace, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(namespace+"\x00"+key))
}

func (rs *resource) createPointCheckout(
	c *gin.Context,
	input checkoutsessionuc.CreateFromPaymentLinkInput,
) (checkoutsessionuc.CreateFromPaymentLinkOutput, error) {
	const op = "paymentlinkrs.resource.createPointCheckout"
	if len(input.IdempotencyKey) > 256 {
		return checkoutsessionuc.CreateFromPaymentLinkOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: idempotency key exceeds 256 bytes", op))
	}

	return rs.pointCheckout.Create(c.Request.Context(), checkoutsessionuc.PointCheckoutFromLinkInput{
		LinkToken: c.Param("token"), Subject: input.ExternalSubjectID,
		CommandID:   checkoutCommand("bnpl:point-checkout:create:"+input.ExternalSubjectID.String(), input.IdempotencyKey),
		AmountMinor: input.RequestedAmountMinor, Currency: input.Currency,
	})
}

// findPointSession first classifies the exact Point request. An accepted Point
// never falls back to Outlet handling if a subsequent operation fails.
func (rs *resource) findPointSession(
	c *gin.Context,
) (PointBuyerSession, checkoutsessionuc.GetPaymentLinkSessionOutput, bool) {
	const op = "paymentlinkrs.resource.findPointSession"
	if rs.pointCheckout == nil {
		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, false
	}

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))

		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, true
	}

	input := PointBuyerSession{
		Token:     model.CheckoutSessionToken(c.Param("session_token")),
		Subject:   auth.SubjectID.AsExternalSubjectID(),
		LinkToken: c.Param("token"),
	}
	output, err := rs.pointCheckout.Get(c.Request.Context(), input)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, false
		}

		serdser.SerErr(c, err)

		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, true
	}

	return input, output, true
}

func (rs *resource) tryGetPointCheckout(c *gin.Context) bool {
	in, output, handled := rs.findPointSession(c)
	if handled && in.Token != "" {
		serdser.Ser(
			c,
			http.StatusOK,
			serdser.SuccessCodePaymentLinkCheckoutSessionRetrieved,
			serdser.SuccessMessagePaymentLinkCheckoutSessionRetrieved,
			toGetCheckoutSessionResponse(c.Request.Context(), output),
		)
	}

	return handled
}

func (rs *resource) trySelectPointCheckout(c *gin.Context) bool {
	input, _, handled := rs.findPointSession(c)
	if !handled || input.Token == "" {
		return handled
	}

	var req selectSelectionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return true
	}

	output, err := rs.pointCheckout.Select(c.Request.Context(), input, req.CreditKind, req.ExpectedEvaluationGeneration)
	if err != nil {
		serdser.SerErr(c, err)

		return true
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutSelectionUpdated,
		serdser.SuccessMessagePaymentLinkCheckoutSelectionUpdated,
		toSelectSelectionResponse(c.Request.Context(), output),
	)

	return true
}

func (rs *resource) tryConfirmPointCheckout(c *gin.Context) bool {
	const op = "paymentlinkrs.resource.tryConfirmPointCheckout"
	input, _, handled := rs.findPointSession(c)
	if !handled || input.Token == "" {
		return handled
	}

	var req confirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return true
	}

	key := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if key == "" || len(key) > 256 {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: a 1 to 256 byte Idempotency-Key is required", op)))

		return true
	}

	command := checkoutCommand("bnpl:point-checkout:confirm:"+input.Token.String(), key)
	input.RetryPaymentToken = req.RetryPaymentToken
	output, err := rs.pointCheckout.Confirm(c.Request.Context(), input, req.EvaluationGeneration, command)
	if err != nil {
		serdser.SerErr(c, err)

		return true
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodePaymentLinkCheckoutConfirmed,
		serdser.SuccessMessagePaymentLinkCheckoutConfirmed,
		toConfirmResponse(c.Request.Context(), output),
	)

	return true
}
