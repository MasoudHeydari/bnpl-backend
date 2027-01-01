package paymentlinkrs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

const offerHTTPToken = model.CheckoutSessionToken("cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
const offerHTTPPath = "/payment-links/example-token/checkout-sessions/" + string(offerHTTPToken)

type offerHTTPLinks struct {
	paymentLinks
	link model.MerchantPaymentLink
}

func (s offerHTTPLinks) LoadUsableByPublicToken(_ context.Context, _ string) (model.MerchantPaymentLink, error) {
	return s.link, nil
}

func (s offerHTTPLinks) LoadHistoricalByPublicToken(_ context.Context, _ string) (model.MerchantPaymentLink, error) {
	return s.link, nil
}

type offerHTTPCheckout struct {
	paymentLinkCheckout
	subject    func(model.ExternalSubjectID)
	get        func(checkoutsessionuc.GetPaymentLinkSessionInput) checkoutsessionuc.GetPaymentLinkSessionOutput
	selectKind func(checkoutsessionuc.SelectPaymentLinkSelectionInput) checkoutsessionuc.SelectSelectionOutput
	confirm    func(checkoutsessionuc.ConfirmPaymentLinkInput) checkoutsessionuc.ConfirmOutput
}

func (s offerHTTPCheckout) ExternalCustomerIDForSubject(_ context.Context, id model.ExternalSubjectID) (model.ExternalCustomerID, error) {
	s.subject(id)

	return model.ExternalCustomerID{1}, nil
}

func (s offerHTTPCheckout) GetPaymentLinkSession(_ context.Context, in checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return s.get(in), nil
}

func (s offerHTTPCheckout) SelectPaymentLinkSelection(_ context.Context, in checkoutsessionuc.SelectPaymentLinkSelectionInput) (checkoutsessionuc.SelectSelectionOutput, error) {
	return s.selectKind(in), nil
}

func (s offerHTTPCheckout) ConfirmPaymentLink(_ context.Context, in checkoutsessionuc.ConfirmPaymentLinkInput) (checkoutsessionuc.ConfirmOutput, error) {
	return s.confirm(in), nil
}

func offerHTTPRouter(t *testing.T, checkout *offerHTTPCheckout) (*gin.Engine, model.MerchantPaymentLinkID) {
	t.Helper()

	provider, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)

	subject := model.SubjectID(uuid.New())
	checkout.subject = func(id model.ExternalSubjectID) { require.Equal(t, subject.AsExternalSubjectID(), id) }
	link := model.MerchantPaymentLink{ID: model.MerchantPaymentLinkID(uuid.New())}
	rs := resource{paymentLink: offerHTTPLinks{link: link}, checkoutSession: checkout}
	engine := gin.New()
	engine.Use(middleware.Language(provider, resti18n.LocaleENUS), func(c *gin.Context) {
		ctx := permission.WithAuthContext(c.Request.Context(), permission.AuthContext{SubjectID: subject})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	engine.GET("/payment-links/:payment_link_token/checkout-sessions/:checkout_session_token", rs.GetCheckoutSession)
	engine.PUT("/payment-links/:payment_link_token/checkout-sessions/:checkout_session_token/selection", rs.SelectSelection)
	engine.POST("/payment-links/:payment_link_token/checkout-sessions/:checkout_session_token/confirm", rs.Confirm)

	return engine, link.ID
}

type responseData map[string]any

func callOfferHTTP(t *testing.T, engine *gin.Engine, method, suffix, body string) responseData {
	t.Helper()

	req := httptest.NewRequest(method, offerHTTPPath+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Idempotency-Key", uuid.NewString())
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var payload struct {
		Data responseData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.NotContains(t, rec.Body.String(), "available_credit_amount_minor")
	require.NotContains(t, rec.Body.String(), "merchant_commission")
	require.NotContains(t, rec.Body.String(), "financing_plan_version_id")

	return payload.Data
}

func installmentOfferFixture() (model.CheckoutSession, checkoutsessionuc.Offer, time.Time) {
	due := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	expires := due.Add(-time.Hour)
	session := model.CheckoutSession{
		PublicToken:          offerHTTPToken,
		PurchaseChannel:      model.PaymentLinkPurchaseChannel,
		Status:               model.OpenCheckoutSessionStatus,
		SelectedCreditKind:   model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 10000,
		EvaluationGeneration: 3,
		Currency:             model.IRRCurrency,
		ExpiresAt:            due,
	}
	offer := checkoutsessionuc.Offer{
		Outcome:                         checkoutsessionuc.ApprovedOfferOutcome,
		CreditKind:                      model.PayInInstallmentsCreditKind,
		AvailableCreditMinor:            80000,
		RequestedAmountMinor:            10000,
		ApprovedFinancedAmountMinor:     10000,
		InstallmentCount:                2,
		PayableNowAmountMinor:           5020,
		TotalPayableAmountMinor:         10047,
		CustomerFinancingFeeAmountMinor: 47,
		Currency:                        model.IRRCurrency,
		OfferExpiresAt:                  &expires,
		FinancingPlan: model.FinancingPlanPresentation{
			Code: "pay_in_2_upfront", Version: 7, InstallmentCount: 2, InitialPaymentRequired: true,
		},
		Installments: []checkoutsessionuc.OfferInstallment{
			{
				InstallmentOrder: 1, DueAt: due, PrincipalAmountMinor: 5000, BaseFeeAmountMinor: 20, TotalAmountMinor: 5020,
			},
			{
				InstallmentOrder: 2, DueAt: due.AddDate(0, 1, 0), PrincipalAmountMinor: 5000, BaseFeeAmountMinor: 27, TotalAmountMinor: 5027,
			},
		},
	}

	return session, offer, due
}

func TestPaymentLinkGetHTTPShowsFrozenOfferAndPrivacySafeCreditOptions(t *testing.T) {
	t.Parallel()

	session, offer, due := installmentOfferFixture()
	checkout := new(offerHTTPCheckout)
	router, linkID := offerHTTPRouter(t, checkout)
	checkout.get = func(in checkoutsessionuc.GetPaymentLinkSessionInput) checkoutsessionuc.GetPaymentLinkSessionOutput {
		require.Equal(t, offerHTTPToken, in.Token)
		require.Equal(t, model.ExternalCustomerID{1}, in.ExternalCustomerID)
		require.Equal(t, linkID, in.PaymentLinkID)

		return checkoutsessionuc.GetPaymentLinkSessionOutput{
			Session:              session,
			Offer:                &offer,
			NewCommitmentAllowed: false,
			CreditOptions: []checkoutsessionuc.CreditOption{
				{
					CreditKind: model.PayInInstallmentsCreditKind,
					Available:  true, PurchaseAllowed: true, InstallmentCount: 2,
					FinancingPlan: model.FinancingPlanPresentation{
						Code: "pay_in_2_upfront", Version: 8, InstallmentCount: 2, InitialPaymentRequired: true,
					},
				},
				{
					CreditKind: model.PayNextMonthCreditKind,
					Reason: &checkoutsessionuc.CreditKindPreviewReason{
						Code: "CREDIT_NOT_ASSIGNED", MessageKey: "error.credit_not_assigned",
					},
				},
			},
		}
	}

	got := callOfferHTTP(t, router, http.MethodGet, "", "")
	require.Equal(t, float64(3), got["evaluation_generation"])
	require.Equal(t, false, got["new_commitment_allowed"])
	require.Equal(t, string(model.PayInInstallmentsCreditKind), got["selected_credit_kind"])
	options := requireType[[]any](t, got["credit_options"])
	require.Len(t, options, 2)
	current := requireType[map[string]any](t, options[0])
	require.Equal(t, float64(8), requireType[map[string]any](t, current["financing_plan"])["version"])
	unavailable := requireType[map[string]any](t, options[1])
	require.Equal(t, map[string]any{
		"code": "CREDIT_NOT_ASSIGNED", "message": "Customer credit has not been assigned.",
	}, unavailable["reason"])

	presented := requireType[map[string]any](t, got["offer"])
	require.Equal(t, map[string]any{
		"code": "pay_in_2_upfront", "version": float64(7), "installment_count": float64(2), "initial_payment_required": true,
	}, presented["financing_plan"])
	require.Equal(t, float64(10000), presented["requested_amount_minor"])
	require.Equal(t, float64(10000), presented["approved_financed_amount_minor"])
	require.Equal(t, float64(0), presented["required_down_payment_amount_minor"])
	require.Equal(t, float64(5020), presented["payable_now_amount_minor"])
	require.Equal(t, float64(10047), presented["total_payable_amount_minor"])
	require.Equal(t, float64(47), presented["customer_financing_fee_amount_minor"])
	require.Equal(t, offer.OfferExpiresAt.Format(time.RFC3339), presented["offer_expires_at"])
	require.Equal(t, []any{
		map[string]any{"installment_order": float64(1), "due_at": due.Format(time.RFC3339), "principal_amount_minor": float64(5000), "base_fee_amount_minor": float64(20), "total_amount_minor": float64(5020)},
		map[string]any{"installment_order": float64(2), "due_at": due.AddDate(0, 1, 0).Format(time.RFC3339), "principal_amount_minor": float64(5000), "base_fee_amount_minor": float64(27), "total_amount_minor": float64(5027)},
	}, presented["installments"])
}

func TestPaymentLinkSelectionHTTPDenialAndSwitchToMonthly(t *testing.T) {
	t.Parallel()

	session, offer, due := installmentOfferFixture()
	checkout := new(offerHTTPCheckout)
	router, linkID := offerHTTPRouter(t, checkout)
	checkout.selectKind = func(in checkoutsessionuc.SelectPaymentLinkSelectionInput) checkoutsessionuc.SelectSelectionOutput {
		require.Equal(t, offerHTTPToken, in.Token)
		require.Equal(t, linkID, in.PaymentLinkID)
		next := session
		next.SelectedCreditKind = in.CreditKind

		if in.CreditKind == model.PayInInstallmentsCreditKind {
			require.Equal(t, 3, in.ExpectedEvaluationGeneration)
			next.EvaluationGeneration = 4

			return checkoutsessionuc.SelectSelectionOutput{
				Session: next, EvaluationGeneration: 4,
				Offer: checkoutsessionuc.Offer{
					Outcome:               checkoutsessionuc.DeniedOfferOutcome,
					AvailableCreditMinor:  100,
					ExposeAvailableCredit: true,
					Reason: &checkoutsessionuc.CreditKindPreviewReason{
						Code: "INSUFFICIENT_AVAILABLE_CREDIT", MessageKey: "error.insufficient_available_credit",
					},
				},
			}
		}

		require.Equal(t, model.PayNextMonthCreditKind, in.CreditKind)
		require.Equal(t, 4, in.ExpectedEvaluationGeneration)
		next.EvaluationGeneration = 5
		monthly := offer
		monthly.CreditKind = model.PayNextMonthCreditKind
		monthly.FinancingPlan = model.FinancingPlanPresentation{Code: "pay_next_month", Version: 2, InstallmentCount: 1}
		monthly.InstallmentCount = 1
		monthly.PayableNowAmountMinor = 0
		monthly.TotalPayableAmountMinor = 10000
		monthly.CustomerFinancingFeeAmountMinor = 0
		monthly.Installments = []checkoutsessionuc.OfferInstallment{
			{InstallmentOrder: 1, DueAt: due.AddDate(0, 1, 0), PrincipalAmountMinor: 10000, TotalAmountMinor: 10000},
		}

		return checkoutsessionuc.SelectSelectionOutput{Session: next, EvaluationGeneration: 5, Offer: monthly}
	}

	denied := callOfferHTTP(t, router, http.MethodPut, "/selection", `{"credit_kind":"pay_in_installments","expected_evaluation_generation":3}`)
	require.Equal(t, float64(4), denied["evaluation_generation"])
	decline := requireType[map[string]any](t, denied["offer"])
	require.Equal(t, "denied", decline["outcome"])
	require.Equal(t, string(model.PayInInstallmentsCreditKind), decline["credit_kind"])
	require.Equal(t, "INSUFFICIENT_AVAILABLE_CREDIT", requireType[map[string]any](t, decline["reason"])["code"])
	require.NotContains(t, decline, "offer_expires_at")
	require.NotContains(t, decline, "installments")

	switched := callOfferHTTP(t, router, http.MethodPut, "/selection", `{"credit_kind":"pay_next_month","expected_evaluation_generation":4}`)
	require.Equal(t, float64(5), switched["evaluation_generation"])
	monthly := requireType[map[string]any](t, switched["offer"])
	require.Equal(t, "approved", monthly["outcome"])
	require.Equal(t, "pay_next_month", monthly["credit_kind"])
	require.Equal(t, float64(0), monthly["payable_now_amount_minor"])
	require.Equal(t, false, requireType[map[string]any](t, monthly["financing_plan"])["initial_payment_required"])
	row := requireType[[]any](t, monthly["installments"])
	require.Len(t, row, 1)
	require.Equal(t, due.AddDate(0, 1, 0).Format(time.RFC3339), requireType[map[string]any](t, row[0])["due_at"])
}

func TestPaymentLinkConfirmHTTPRequiresAcceptanceOfUpdatedOffer(t *testing.T) {
	t.Parallel()

	session, offer, _ := installmentOfferFixture()
	checkout := new(offerHTTPCheckout)
	router, _ := offerHTTPRouter(t, checkout)
	checkout.confirm = func(in checkoutsessionuc.ConfirmPaymentLinkInput) checkoutsessionuc.ConfirmOutput {
		next := session
		next.EvaluationGeneration = 4

		if in.EvaluationGeneration == 3 {
			offer.FinancingPlan = model.FinancingPlanPresentation{Code: "pay_in_2_deferred", Version: 1, InstallmentCount: 2}
			offer.PayableNowAmountMinor = 0

			return checkoutsessionuc.ConfirmOutput{
				Session: next, ReconfirmRequired: true, Offer: offer,
			}
		}

		require.Equal(t, 4, in.EvaluationGeneration)
		next.Status = model.CompletedCheckoutSessionStatus

		return checkoutsessionuc.ConfirmOutput{Session: next}
	}

	updated := callOfferHTTP(t, router, http.MethodPost, "/confirm", `{"expected_evaluation_generation":3}`)
	require.Equal(t, true, updated["reconfirm_required"])
	require.Equal(t, false, updated["payment_required"])
	require.Equal(t, float64(4), updated["evaluation_generation"])
	require.NotContains(t, updated, "redirect_url")
	refreshed := requireType[map[string]any](t, updated["offer"])
	require.Equal(t, map[string]any{
		"code": "pay_in_2_deferred", "version": float64(1), "installment_count": float64(2), "initial_payment_required": false,
	}, refreshed["financing_plan"])
	accepted := callOfferHTTP(t, router, http.MethodPost, "/confirm", `{"expected_evaluation_generation":4}`)
	require.Equal(t, false, accepted["reconfirm_required"])
	require.Equal(t, "completed", accepted["status"])
	require.NotContains(t, accepted, "offer")
}

func TestPaymentLinkConfirmHTTPRequiresAndPassesIdempotencyKey(t *testing.T) {
	t.Parallel()
	checkout := new(offerHTTPCheckout)
	router, _ := offerHTTPRouter(t, checkout)
	body := `{"expected_evaluation_generation":4}`
	calls := 0
	checkout.confirm = func(in checkoutsessionuc.ConfirmPaymentLinkInput) checkoutsessionuc.ConfirmOutput {
		calls++
		require.Equal(t, "same-buyer-command", in.IdempotencyKey)
		return checkoutsessionuc.ConfirmOutput{Session: model.CheckoutSession{PublicToken: offerHTTPToken, Status: model.ProcessingCheckoutSessionStatus}}
	}

	for _, tc := range []struct {
		name, path, body string
		values           []string
	}{
		{name: "missing", body: body},
		{name: "empty", body: body, values: []string{"  "}},
		{name: "too long", body: body, values: []string{strings.Repeat("x", 257)}},
		{name: "duplicate", body: body, values: []string{"same", "same"}},
		{name: "ambiguous", body: body, values: []string{"one,two"}},
		{name: "query not header", path: "?Idempotency-Key=body-key", body: body},
		{name: "body not header", body: `{"expected_evaluation_generation":4,"idempotency_key":"body-key"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, offerHTTPPath+"/confirm"+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			for _, value := range tc.values {
				req.Header.Add("Idempotency-Key", value)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Zero(t, calls)
		})
	}

	req := httptest.NewRequest(http.MethodPost, offerHTTPPath+"/confirm", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", " same-buyer-command ")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, calls)
}

func requireType[T any](t *testing.T, value any) T {
	t.Helper()

	typed, ok := value.(T)
	require.True(t, ok, "unexpected JSON value: %#v", value)

	return typed
}
