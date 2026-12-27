package paymentlinkrs

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

func serCancel(c *gin.Context, out checkoutsessionuc.CancelOutput) {
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeCheckoutSessionCanceled, serdser.SuccessMessageCheckoutSessionCanceled,
		checkoutprojection.CancelResponse(out))
}

type resolvePublicResponse struct {
	PreviewOnly         bool                            `json:"preview_only" example:"false"`
	ExternalMerchantID  model.ExternalMerchantID        `json:"external_merchant_id" format:"uuid"`
	ExternalOutletID    *model.ExternalOutletID         `json:"external_outlet_id,omitempty" format:"uuid"`
	MerchantDisplayName string                          `json:"merchant_display_name"`
	OutletDisplayName   string                          `json:"outlet_display_name,omitempty"`
	PurchaseChannel     model.PurchaseChannel           `json:"purchase_channel" enums:"payment_link"`
	LinkStatus          model.MerchantPaymentLinkStatus `json:"link_status" enums:"active,retiring"`
	ValidUntil          *time.Time                      `json:"valid_until,omitempty"`
}

type createCheckoutSessionRequest struct {
	RequestedAmountMinor uint64         `json:"requested_amount_minor" binding:"required,min=1"`
	Currency             model.Currency `json:"currency" binding:"required"`
}

type createCheckoutSessionResponse struct {
	PreviewOnly          bool                        `json:"preview_only" example:"false"`
	CheckoutSessionToken string                      `json:"checkout_session_token"`
	Status               model.CheckoutSessionStatus `json:"status"`
	PurchaseChannel      model.PurchaseChannel       `json:"purchase_channel" enums:"payment_link"`
	EvaluationGeneration int                         `json:"evaluation_generation"`
	RequestedAmountMinor uint64                      `json:"requested_amount_minor"`
	Currency             model.Currency              `json:"currency"`
	ExpiresAt            time.Time                   `json:"expires_at"`
	Replayed             bool                        `json:"replayed"`
}

type selectSelectionRequest struct {
	CreditKind                   model.CreditKind `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	ExpectedEvaluationGeneration int              `json:"expected_evaluation_generation" binding:"required,min=1"`
}

type confirmRequest struct {
	EvaluationGeneration int    `json:"evaluation_generation" binding:"required,min=1"`
	RetryPaymentToken    string `json:"retry_payment_token,omitempty" binding:"omitempty,uuid"`
}

type getCheckoutSessionResponse struct {
	CheckoutSessionToken string                                        `json:"checkout_session_token"`
	Status               model.CheckoutSessionStatus                   `json:"status"`
	PurchaseChannel      model.PurchaseChannel                         `json:"purchase_channel" enums:"payment_link"`
	EvaluationGeneration int                                           `json:"evaluation_generation"`
	SelectedCreditKind   model.CreditKind                              `json:"selected_credit_kind,omitempty"`
	RequestedAmountMinor uint64                                        `json:"requested_amount_minor"`
	Currency             model.Currency                                `json:"currency"`
	CreditOptions        []checkoutprojection.HostedCreditOptionSchema `json:"credit_options"`
	// NewCommitmentAllowed reflects current source-link admission, not an acceptance guarantee.
	NewCommitmentAllowed  bool                                  `json:"new_commitment_allowed"`
	RetryPaymentAvailable bool                                  `json:"retry_payment_available"`
	RetryPaymentToken     string                                `json:"retry_payment_token,omitempty"`
	NextAction            string                                `json:"next_action,omitempty"`
	Offer                 *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
	ExpiresAt             time.Time                             `json:"expires_at"`
}

type selectSelectionResponse struct {
	CheckoutSessionToken string                                `json:"checkout_session_token"`
	Status               model.CheckoutSessionStatus           `json:"status"`
	SelectedCreditKind   model.CreditKind                      `json:"selected_credit_kind"`
	EvaluationGeneration int                                   `json:"evaluation_generation"`
	ExpiresAt            time.Time                             `json:"expires_at"`
	Offer                *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
}

type confirmResponse struct {
	CheckoutSessionToken string                                `json:"checkout_session_token"`
	Status               model.CheckoutSessionStatus           `json:"status"`
	EvaluationGeneration int                                   `json:"evaluation_generation"`
	ReconfirmRequired    bool                                  `json:"reconfirm_required"`
	PaymentRequired      bool                                  `json:"payment_required"`
	RedirectURL          string                                `json:"redirect_url,omitempty"`
	ExpiresAt            string                                `json:"expires_at,omitempty"`
	Offer                *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
}

func toResolvePublicInput(
	c *gin.Context,
	rs *resource,
) (merchantpaymentlinkuc.ResolvePublicInput, bool) {
	token := c.Param("token")
	if token == "" {
		serdser.SerValidationErr(c, "token", "validation.payment_link_token_required")
		return merchantpaymentlinkuc.ResolvePublicInput{}, false
	}

	clientIP := singleHeaderValue(c, header.InternalPaymentLinkClientIP)
	proxyProof := singleHeaderValue(c, header.InternalPaymentLinkProxyProof)

	return merchantpaymentlinkuc.ResolvePublicInput{
		PublicToken:      token,
		TrustedClientKey: rs.paymentLink.TrustedClientKey(clientIP, proxyProof),
	}, true
}

func singleHeaderValue(c *gin.Context, name string) string {
	values := c.Request.Header.Values(name)
	if len(values) != 1 {
		return ""
	}

	return strings.TrimSpace(values[0])
}

func toResolvePublicResponse(output merchantpaymentlinkuc.ResolvePublicOutput) resolvePublicResponse {
	var outlet *model.ExternalOutletID
	if !output.ExternalOutletID.IsZero() {
		outlet = &output.ExternalOutletID
	}

	return resolvePublicResponse{
		PreviewOnly:         output.PreviewOnly,
		ExternalMerchantID:  output.ExternalMerchantID,
		ExternalOutletID:    outlet,
		MerchantDisplayName: output.MerchantDisplayName,
		OutletDisplayName:   output.OutletDisplayName,
		PurchaseChannel:     output.PurchaseChannel,
		LinkStatus:          output.LinkStatus,
		ValidUntil:          output.ValidUntil,
	}
}

func toCreateCheckoutSessionInput(c *gin.Context) (checkoutsessionuc.CreateFromPaymentLinkInput, bool) {
	const op = "paymentlinkrs.toCreateCheckoutSessionInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))
		return checkoutsessionuc.CreateFromPaymentLinkInput{}, false
	}

	idempotencyKey := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if idempotencyKey == "" {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return checkoutsessionuc.CreateFromPaymentLinkInput{}, false
	}

	var req createCheckoutSessionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.CreateFromPaymentLinkInput{}, false
	}

	return checkoutsessionuc.CreateFromPaymentLinkInput{
		RequestedAmountMinor: req.RequestedAmountMinor,
		Currency:             req.Currency,
		IdempotencyKey:       idempotencyKey,
		ExternalSubjectID:    authCtx.SubjectID.AsExternalSubjectID(),
	}, true
}

func toCreateCheckoutSessionResponse(
	output checkoutsessionuc.CreateFromPaymentLinkOutput,
) createCheckoutSessionResponse {
	return createCheckoutSessionResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		PurchaseChannel:      output.Session.PurchaseChannel,
		EvaluationGeneration: output.Session.EvaluationGeneration,
		RequestedAmountMinor: output.Session.RequestedAmountMinor,
		Currency:             output.Session.Currency,
		ExpiresAt:            output.Session.ExpiresAt,
		Replayed:             output.Result == checkoutsessionuc.CreateResultAlreadyExists,
	}
}

func toGetCheckoutSessionInput(
	c *gin.Context,
	rs *resource,
) (checkoutsessionuc.GetPaymentLinkSessionInput, bool) {
	const op = "paymentlinkrs.toGetCheckoutSessionInput"

	link, externalCustomerID, sessionToken, ok := resolveOwnedSessionParams(c, rs, op)
	if !ok {
		return checkoutsessionuc.GetPaymentLinkSessionInput{}, false
	}

	return checkoutsessionuc.GetPaymentLinkSessionInput{
		Token:              sessionToken,
		ExternalCustomerID: externalCustomerID,
		PaymentLinkID:      link.ID,
	}, true
}

func toGetCheckoutSessionResponse(
	ctx context.Context,
	output checkoutsessionuc.GetPaymentLinkSessionOutput,
) getCheckoutSessionResponse {
	options := make([]checkoutprojection.HostedCreditOptionSchema, 0, len(output.CreditOptions))
	for _, option := range output.CreditOptions {
		options = append(options, checkoutprojection.ProjectPaymentLinkCreditOption(ctx, option))
	}

	nextAction := ""
	if output.RetryPaymentAvailable {
		nextAction = "retry_payment"
	}

	return getCheckoutSessionResponse{
		RetryPaymentAvailable: output.RetryPaymentAvailable,
		RetryPaymentToken:     output.RetryPaymentToken,
		NextAction:            nextAction,
		CheckoutSessionToken:  output.Session.PublicToken.String(),
		Status:                output.Session.Status,
		PurchaseChannel:       output.Session.PurchaseChannel,
		EvaluationGeneration:  output.Session.EvaluationGeneration,
		SelectedCreditKind:    output.Session.SelectedCreditKind,
		RequestedAmountMinor:  output.Session.RequestedAmountMinor,
		Currency:              output.Session.Currency,
		CreditOptions:         options,
		NewCommitmentAllowed:  output.NewCommitmentAllowed,
		Offer:                 projectCheckoutOffer(ctx, output.Offer, output.Session),
		ExpiresAt:             output.Session.ExpiresAt,
	}
}

func projectCheckoutOffer(
	ctx context.Context,
	offer *checkoutsessionuc.Offer,
	session model.CheckoutSession,
) *checkoutprojection.HostedOfferSchema {
	if offer == nil {
		return nil
	}

	return checkoutprojection.ProjectPaymentLinkOffer(ctx, *offer, session)
}

func toSelectSelectionInput(
	c *gin.Context,
	rs *resource,
) (checkoutsessionuc.SelectPaymentLinkSelectionInput, bool) {
	const op = "paymentlinkrs.toSelectSelectionInput"

	link, externalCustomerID, sessionToken, ok := resolveOwnedSessionParams(c, rs, op)
	if !ok {
		return checkoutsessionuc.SelectPaymentLinkSelectionInput{}, false
	}

	var req selectSelectionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.SelectPaymentLinkSelectionInput{}, false
	}

	return checkoutsessionuc.SelectPaymentLinkSelectionInput{
		Token:                        sessionToken,
		ExternalCustomerID:           externalCustomerID,
		PaymentLinkID:                link.ID,
		CreditKind:                   req.CreditKind,
		ExpectedEvaluationGeneration: req.ExpectedEvaluationGeneration,
	}, true
}

func toSelectSelectionResponse(
	ctx context.Context,
	output checkoutsessionuc.SelectSelectionOutput,
) selectSelectionResponse {
	return selectSelectionResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		SelectedCreditKind:   output.Session.SelectedCreditKind,
		EvaluationGeneration: output.EvaluationGeneration,
		Offer:                checkoutprojection.ProjectPaymentLinkOffer(ctx, output.Offer, output.Session),
		ExpiresAt:            output.Session.ExpiresAt,
	}
}

func toConfirmInput(
	c *gin.Context,
	rs *resource,
) (checkoutsessionuc.ConfirmPaymentLinkInput, bool) {
	const op = "paymentlinkrs.toConfirmInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	link, externalCustomerID, sessionToken, ok := resolveOwnedSessionParams(c, rs, op)
	if !ok {
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	var req confirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	key := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if key == "" || len(key) > 256 {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: a 1 to 256 byte Idempotency-Key is required", op)))
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	return checkoutsessionuc.ConfirmPaymentLinkInput{
		IdempotencyKey: key, RetryPaymentToken: req.RetryPaymentToken,
		Token:                sessionToken,
		ExternalCustomerID:   externalCustomerID,
		PaymentLinkID:        link.ID,
		EvaluationGeneration: req.EvaluationGeneration,
		TenantID:             authCtx.TenantID,
		ContextID:            authCtx.ContextID,
	}, true
}

func toConfirmResponse(ctx context.Context, output checkoutsessionuc.ConfirmOutput) confirmResponse {
	resp := confirmResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		EvaluationGeneration: output.Session.EvaluationGeneration,
		ReconfirmRequired:    output.ReconfirmRequired,
	}

	if output.ReconfirmRequired {
		resp.Offer = checkoutprojection.ProjectPaymentLinkOffer(ctx, output.Offer, output.Session)

		return resp
	}

	resp.PaymentRequired = output.PaymentRequired
	if output.PaymentRequired {
		resp.RedirectURL = strings.TrimSpace(output.Payment.PaymentLink)
		resp.ExpiresAt = strings.TrimSpace(output.Payment.ExpiresAt)
	}

	return resp
}

func resolveOwnedSessionParams(
	c *gin.Context,
	rs *resource,
	op string,
) (model.MerchantPaymentLink, model.ExternalCustomerID, model.CheckoutSessionToken, bool) {
	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	var link model.MerchantPaymentLink

	if token := c.Param("token"); token != "" {
		var err error

		link, err = rs.paymentLink.LoadHistoricalByPublicToken(c.Request.Context(), token)
		if err != nil {
			serdser.SerErr(c, err)
			return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
		}
	}

	sessionToken, err := model.ParseCheckoutSessionToken(c.Param("session_token"))
	if err != nil {
		serdser.SerErr(c, cerr.NewPublic(
			cerr.CodeInvalidArgument,
			"error.checkout_session_id_invalid",
			err,
			cerr.Details{Fields: []string{"session_token"}},
		))
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	externalCustomerID, err := rs.checkoutSession.ExternalCustomerIDForSubject(
		c.Request.Context(),
		authCtx.SubjectID.AsExternalSubjectID(),
	)
	if err != nil {
		serdser.SerErr(c, err)
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	return link, externalCustomerID, sessionToken, true
}
