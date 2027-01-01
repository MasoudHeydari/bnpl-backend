package paymentlinkrs

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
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
	Description          string         `json:"description,omitempty" binding:"omitempty,max=512"`
	RequestedAmountMinor uint64         `json:"requested_amount_minor" binding:"required,min=1"`
	Currency             model.Currency `json:"currency" binding:"required"`
}

type createCheckoutSessionResponse struct {
	Description          string                      `json:"description,omitempty" i18n:"verbatim"`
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
	// Point: provide only the exact eligible plan version. Outlet: omit it.
	PlanVersionID *model.FinancingPlanVersionID `json:"financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	// Outlet: provide only the credit kind. Point: omit it.
	CreditKind                   *model.CreditKind `json:"credit_kind,omitempty" binding:"omitempty" enums:"pay_in_installments,pay_next_month"`
	ExpectedEvaluationGeneration int               `json:"expected_evaluation_generation" binding:"required,min=1"`
}

type confirmRequest struct {
	EvaluationGeneration int                                 `json:"expected_evaluation_generation" binding:"required,min=1"`
	SepRetry             *checkoutprojection.SepRetryRequest `json:"sep_retry,omitempty"`
}

type pointPurchaseReceiptResponse struct {
	ID                   model.ContractID             `json:"receipt_id" swaggertype:"string" format:"uuid"`
	BuyerReference       model.CustomerID             `json:"buyer_reference" swaggertype:"string" format:"uuid"`
	MerchantDisplayName  string                       `json:"merchant_display_name"`
	PurchaseChannel      model.PurchaseChannel        `json:"purchase_channel"`
	PlanID               model.FinancingPlanID        `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID        model.FinancingPlanVersionID `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode             string                       `json:"financing_plan_code"`
	CreditKind           model.CreditKind             `json:"credit_kind"`
	InstallmentCount     int                          `json:"installment_count"`
	RequestedAmountMinor uint64                       `json:"requested_amount_minor"`
	// Nil expresses an unresolved/missing local payment observation, not zero received.
	UpfrontReceivedMinor *uint64                     `json:"upfront_received_amount_minor"`
	FinancedAmountMinor  uint64                      `json:"financed_amount_minor"`
	Currency             model.Currency              `json:"currency"`
	PurchasedAt          time.Time                   `json:"purchased_at"`
	CompletedAt          time.Time                   `json:"completed_at"`
	PurchaseStatus       model.CheckoutSessionStatus `json:"purchase_status"`
	ContractStatus       model.ContractStatus        `json:"contract_status"`
	Description          string                      `json:"description,omitempty" i18n:"verbatim"`
}

func toPointPurchaseReceipt(receipt *model.PointPurchaseReceipt) *pointPurchaseReceiptResponse {
	if receipt == nil {
		return nil
	}
	out := pointPurchaseReceiptResponse(*receipt)
	return &out
}

type getCheckoutSessionResponse struct {
	Payment               *checkoutprojection.PaymentSchema             `json:"payment,omitempty"`
	Receipt               *pointPurchaseReceiptResponse                 `json:"receipt,omitempty"`
	SelectedPlanID        *model.FinancingPlanID                        `json:"selected_financing_plan_id,omitempty" swaggertype:"string" format:"uuid"`
	SelectedPlanVersionID *model.FinancingPlanVersionID                 `json:"selected_financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	Description           string                                        `json:"description,omitempty" i18n:"verbatim"`
	CheckoutSessionToken  string                                        `json:"checkout_session_token"`
	Status                model.CheckoutSessionStatus                   `json:"status"`
	PurchaseChannel       model.PurchaseChannel                         `json:"purchase_channel" enums:"payment_link"`
	EvaluationGeneration  int                                           `json:"evaluation_generation"`
	SelectedCreditKind    model.CreditKind                              `json:"selected_credit_kind,omitempty"`
	RequestedAmountMinor  uint64                                        `json:"requested_amount_minor"`
	Currency              model.Currency                                `json:"currency"`
	CreditOptions         []checkoutprojection.HostedCreditOptionSchema `json:"credit_options"`
	// NewCommitmentAllowed reflects current source-link admission, not an acceptance guarantee.
	NewCommitmentAllowed  bool                                        `json:"new_commitment_allowed"`
	RetryPaymentAvailable bool                                        `json:"payment_retry_available"`
	SepRetry              *checkoutprojection.SepRetryCandidateSchema `json:"sep_retry,omitempty"`
	ReplacementCreated    bool                                        `json:"replacement_attempt_created,omitempty"`
	NextAction            string                                      `json:"next_action,omitempty"`
	Offer                 *checkoutprojection.HostedOfferSchema       `json:"offer,omitempty"`
	ExpiresAt             time.Time                                   `json:"expires_at"`
}

type selectSelectionResponse struct {
	SelectedPlanID        *model.FinancingPlanID                `json:"selected_financing_plan_id,omitempty" swaggertype:"string" format:"uuid"`
	SelectedPlanVersionID *model.FinancingPlanVersionID         `json:"selected_financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	CheckoutSessionToken  string                                `json:"checkout_session_token"`
	Status                model.CheckoutSessionStatus           `json:"status"`
	SelectedCreditKind    model.CreditKind                      `json:"selected_credit_kind"`
	EvaluationGeneration  int                                   `json:"evaluation_generation"`
	ExpiresAt             time.Time                             `json:"expires_at"`
	Offer                 *checkoutprojection.HostedOfferSchema `json:"offer,omitempty"`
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
	Payment              *checkoutprojection.PaymentSchema     `json:"payment,omitempty"`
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
		Description:          req.Description,
		Currency:             req.Currency,
		IdempotencyKey:       idempotencyKey,
		ExternalSubjectID:    authCtx.SubjectID.AsExternalSubjectID(),
	}, true
}

func toCreateCheckoutSessionResponse(
	output checkoutsessionuc.CreateFromPaymentLinkOutput,
) createCheckoutSessionResponse {
	return createCheckoutSessionResponse{
		Description:          output.Session.PointPurchaseDescription,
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

	resp := getCheckoutSessionResponse{
		Payment:               checkoutprojection.Payment(output.Payment),
		Receipt:               toPointPurchaseReceipt(output.Receipt),
		Description:           output.Session.PointPurchaseDescription,
		RetryPaymentAvailable: output.RetryPaymentAvailable,
		SepRetry:              checkoutprojection.ProjectSepRetryCandidate(ctx, output.SepRetryPredecessor),
		ReplacementCreated:    output.ReplacementCreated,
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
	if output.PointPlan.IsValid() {
		resp.SelectedPlanID = &output.PointPlan.PlanID
		resp.SelectedPlanVersionID = &output.PointPlan.PlanVersionID
	}
	return resp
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

func toSelectSelectionResponse(
	ctx context.Context,
	output checkoutsessionuc.SelectSelectionOutput,
) selectSelectionResponse {
	resp := selectSelectionResponse{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		SelectedCreditKind:   output.Session.SelectedCreditKind,
		EvaluationGeneration: output.EvaluationGeneration,
		Offer:                checkoutprojection.ProjectPaymentLinkOffer(ctx, output.Offer, output.Session),
		ExpiresAt:            output.Session.ExpiresAt,
	}
	if output.PointPlan.IsValid() {
		resp.SelectedPlanID = &output.PointPlan.PlanID
		resp.SelectedPlanVersionID = &output.PointPlan.PlanVersionID
	}
	return resp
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
	resp.Payment = checkoutprojection.CheckoutPayment(output)
	if output.PaymentRequired {
		resp.RedirectURL = strings.TrimSpace(output.Payment.PaymentLink)
		resp.ExpiresAt = strings.TrimSpace(output.Payment.ExpiresAt)
	}

	return resp
}

func resolvePublicParams(c *gin.Context) (token, clientIP, proxyProof string, ok bool) {
	token = c.Param("payment_link_token")
	if token == "" {
		serdser.SerValidationErr(c, "payment_link_token", "validation.payment_link_token_required")
		return "", "", "", false
	}
	return token, singleHeaderValue(c, header.InternalPaymentLinkClientIP), singleHeaderValue(c, header.InternalPaymentLinkProxyProof), true
}

func toResolvePublicInput(token, trustedClientKey string) merchantpaymentlinkuc.ResolvePublicInput {
	return merchantpaymentlinkuc.ResolvePublicInput{PublicToken: token, TrustedClientKey: trustedClientKey}
}

func checkoutAuth(c *gin.Context, op string) (permission.AuthContext, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))
	}
	return auth, ok
}

func publicLinkToken(c *gin.Context) string { return c.Param("payment_link_token") }

func ownedSessionToken(c *gin.Context) (model.CheckoutSessionToken, bool) {
	token, err := model.ParseCheckoutSessionToken(c.Param("checkout_session_token"))
	if err != nil {
		serdser.SerErr(c, errInvalidSessionToken(err))
		return "", false
	}
	return token, true
}

func toGetCheckoutSessionInput(link model.MerchantPaymentLink, externalCustomerID model.ExternalCustomerID, sessionToken model.CheckoutSessionToken) checkoutsessionuc.GetPaymentLinkSessionInput {
	return checkoutsessionuc.GetPaymentLinkSessionInput{
		Token: sessionToken, ExternalCustomerID: externalCustomerID, PaymentLinkID: link.ID,
	}
}

func toSelectSelectionInput(c *gin.Context, link model.MerchantPaymentLink, externalCustomerID model.ExternalCustomerID, sessionToken model.CheckoutSessionToken) (checkoutsessionuc.SelectPaymentLinkSelectionInput, bool) {
	var req selectSelectionRequest
	if !serdser.Bind(c, &req, selectionCommandJSON{}) {
		return checkoutsessionuc.SelectPaymentLinkSelectionInput{}, false
	}

	if req.PlanVersionID != nil || req.CreditKind == nil || !req.CreditKind.IsValid() {
		serdser.SerValidationErr(c, "credit_kind", "validation.request_payload_invalid")
		return checkoutsessionuc.SelectPaymentLinkSelectionInput{}, false
	}

	return checkoutsessionuc.SelectPaymentLinkSelectionInput{
		Token:                        sessionToken,
		ExternalCustomerID:           externalCustomerID,
		PaymentLinkID:                link.ID,
		CreditKind:                   *req.CreditKind,
		ExpectedEvaluationGeneration: req.ExpectedEvaluationGeneration,
	}, true
}

func toConfirmInput(
	c *gin.Context,
	authCtx permission.AuthContext,
	link model.MerchantPaymentLink,
	externalCustomerID model.ExternalCustomerID,
	sessionToken model.CheckoutSessionToken,
) (checkoutsessionuc.ConfirmPaymentLinkInput, bool) {
	const op = "paymentlinkrs.toConfirmInput"

	var req confirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	key, valid := header.CheckoutIdempotencyKey(c.Request.Header)
	if !valid {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: a 1 to 256 byte Idempotency-Key is required", op)))
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	selection, err := req.SepRetry.Selection()
	if err != nil {
		serdser.SerErr(c, err)
		return checkoutsessionuc.ConfirmPaymentLinkInput{}, false
	}

	return checkoutsessionuc.ConfirmPaymentLinkInput{
		IdempotencyKey:       key,
		SepRetry:             selection,
		Token:                sessionToken,
		ExternalCustomerID:   externalCustomerID,
		PaymentLinkID:        link.ID,
		EvaluationGeneration: req.EvaluationGeneration,
		TenantID:             authCtx.TenantID,
		ContextID:            authCtx.ContextID,
	}, true
}

// PointBuyerSession identifies a checkout using the authenticated subject
// and opaque public tokens. No local ID or Point revision is trusted here.
type PointBuyerSession struct {
	Token     model.CheckoutSessionToken
	Subject   model.ExternalSubjectID
	LinkToken string
	// ConfirmationObservation comes solely from the server's successful Point
	// classification, never from a bound HTTP request or public projection.
	ConfirmationObservation *checkoutsessionuc.PointConfirmationObservation
	SepRetry                *commandreceipt.CheckoutSepRetrySelection
}

// checkoutCommand derives a stable scoped correlation UUID from the existing
// opaque 1–256 byte idempotency key. It is not a token or credential.
func checkoutCommand(namespace, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(namespace+"\x00"+key))
}

func toPointCreateInput(c *gin.Context, input checkoutsessionuc.CreateFromPaymentLinkInput) (checkoutsessionuc.PointCheckoutFromLinkInput, error) {
	const op = "paymentlinkrs.resource.createPointCheckout"
	if len(input.IdempotencyKey) > 256 {
		return checkoutsessionuc.PointCheckoutFromLinkInput{}, cerr.InvalidArgument(fmt.Errorf("%s: idempotency key exceeds 256 bytes", op))
	}

	return checkoutsessionuc.PointCheckoutFromLinkInput{
		LinkToken: c.Param("payment_link_token"), Subject: input.ExternalSubjectID,
		CommandID:   checkoutCommand("bnpl:point-checkout:create:"+input.ExternalSubjectID.String(), input.IdempotencyKey),
		AmountMinor: input.RequestedAmountMinor, Currency: input.Currency, Description: input.Description,
	}, nil
}

func toPointBuyerSession(c *gin.Context, op string) (PointBuyerSession, bool) {
	auth, ok := checkoutAuth(c, op)
	if !ok {
		return PointBuyerSession{}, false
	}
	return PointBuyerSession{
		Token:     model.CheckoutSessionToken(c.Param("checkout_session_token")),
		Subject:   auth.SubjectID.AsExternalSubjectID(),
		LinkToken: publicLinkToken(c),
	}, true
}

type pointSelectSelectionRequest struct {
	PlanVersionID                model.FinancingPlanVersionID `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedEvaluationGeneration int                          `json:"expected_evaluation_generation" binding:"required,min=1"`
}

// selectionCommandJSON retains the normal validator and error mapping, while
// rejecting unknown fields and trailing documents rather than silently choosing
// one of two ambiguous instructions.
type selectionCommandJSON struct{}

func (selectionCommandJSON) Name() string { return "json" }

func (selectionCommandJSON) Bind(request *http.Request, input any) error {
	const op = "paymentlinkrs.selectionCommandJSON.Bind"

	trailing, err := serdser.DecodeStrictJSON(request.Body, input)
	if err != nil {
		return fmt.Errorf("%s: decode one selection document: %w", op, err)
	}

	if trailing {
		return fmt.Errorf("%s: multiple selection documents are not allowed", op)
	}

	return binding.Validator.ValidateStruct(input)
}

func pointSelectionRequest(c *gin.Context) (pointSelectSelectionRequest, bool) {
	var req selectSelectionRequest
	if !serdser.Bind(c, &req, selectionCommandJSON{}) {
		return pointSelectSelectionRequest{}, false
	}

	if req.PlanVersionID == nil || req.PlanVersionID.IsZero() {
		serdser.SerValidationErr(c, "financing_plan_version_id", "validation.required")
		return pointSelectSelectionRequest{}, false
	}

	if req.CreditKind != nil {
		serdser.SerValidationErr(c, "credit_kind", "validation.request_payload_invalid")
		return pointSelectSelectionRequest{}, false
	}

	return pointSelectSelectionRequest{PlanVersionID: *req.PlanVersionID, ExpectedEvaluationGeneration: req.ExpectedEvaluationGeneration}, true
}

func pointConfirmRequest(c *gin.Context, input *PointBuyerSession) (int, uuid.UUID, bool) {
	const op = "paymentlinkrs.resource.tryConfirmPointCheckout"
	var req confirmRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return 0, uuid.Nil, false
	}
	key, valid := header.CheckoutIdempotencyKey(c.Request.Header)
	if !valid {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: a 1 to 256 byte Idempotency-Key is required", op)))
		return 0, uuid.Nil, false
	}
	selection, err := req.SepRetry.Selection()
	if err != nil {
		serdser.SerErr(c, err)
		return 0, uuid.Nil, false
	}

	input.SepRetry = selection
	return req.EvaluationGeneration, checkoutCommand("bnpl:point-checkout:confirm:"+input.Token.String(), key), true
}
