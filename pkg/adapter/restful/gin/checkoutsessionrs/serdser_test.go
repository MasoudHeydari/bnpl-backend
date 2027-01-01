package checkoutsessionrs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

func TestToOfferResponse_DeniedOmitsFinancingFields(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(checkoutprojection.Offer(checkoutsessionuc.Offer{
		Outcome:              checkoutsessionuc.DeniedOfferOutcome,
		AvailableCreditMinor: 250_000,
	}))
	require.NoError(t, err)
	require.JSONEq(t, `{"outcome":"denied"}`, string(raw))
}

func TestToOfferResponse_DeniedCapacityShortfallExposesAvailableCredit(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(checkoutprojection.Offer(checkoutsessionuc.Offer{
		Outcome:               checkoutsessionuc.DeniedOfferOutcome,
		AvailableCreditMinor:  75_000,
		ExposeAvailableCredit: true,
	}))
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "denied", decoded["outcome"])
	require.EqualValues(t, 75_000, decoded["available_credit_amount_minor"])
	require.NotContains(t, decoded, "requested_amount_minor")
	require.NotContains(t, decoded, "installments")
}

func TestToOfferResponse_ApprovedKeepsZeroDownPayment(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(checkoutprojection.Offer(checkoutsessionuc.Offer{
		Outcome:              checkoutsessionuc.ApprovedOfferOutcome,
		RequestedAmountMinor: 1000,
		Currency:             model.Currency("IRR"),
	}))
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "required_down_payment_amount_minor")
	require.Contains(t, decoded, "approved_financed_amount_minor")
}

func TestToConfirmResponse_ReconfirmCarriesOfferWithoutContract(t *testing.T) {
	t.Parallel()

	session := model.CheckoutSession{
		ID:                   model.CheckoutSessionID(uuid.New()),
		Status:               model.OpenCheckoutSessionStatus,
		EvaluationGeneration: 2,
	}

	resp := toConfirmResponse(checkoutsessionuc.ConfirmOutput{
		ReconfirmRequired: true,
		Session:           session,
		Offer:             checkoutsessionuc.Offer{Outcome: checkoutsessionuc.ApprovedOfferOutcome},
	})

	require.True(t, resp.ReconfirmRequired)
	require.Nil(t, resp.Contract)
	require.Empty(t, resp.RedirectURL)
	require.NotNil(t, resp.Offer)
	require.Equal(t, 2, resp.EvaluationGeneration)
	require.False(t, resp.PaymentRequired)

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assertNoExternalPaymentLeak(t, string(raw))
}

func TestToConfirmResponse_PaymentRequiredExposesRedirectOnly(t *testing.T) {
	t.Parallel()

	sessionID := model.CheckoutSessionID(uuid.New())
	contractID := model.ContractID(uuid.New())
	expiresAt := "2026-10-05T14:30:00Z"

	resp := toConfirmResponse(checkoutsessionuc.ConfirmOutput{
		Session: model.CheckoutSession{
			ID:                   sessionID,
			Status:               model.ProcessingCheckoutSessionStatus,
			EvaluationGeneration: 1,
		},
		Contract: model.Contract{
			ID:     contractID,
			Status: model.PaymentPendingContractStatus,
		},
		PaymentRequired: true,
		Payment: contractuc.CheckoutPaymentOutput{
			PaymentLink:            "https://pay.example/session/abc",
			PaymentSessionID:       "fps_secret",
			PaymentIntentID:        "fpi_secret",
			PaymentAttemptID:       uuid.NewString(),
			InvoiceID:              "inv_secret",
			ExpiresAt:              expiresAt,
			ReusedIdempotentResult: true,
		},
	})

	require.False(t, resp.ReconfirmRequired)
	require.True(t, resp.PaymentRequired)
	require.Equal(t, "https://pay.example/session/abc", resp.RedirectURL)
	require.Equal(t, expiresAt, resp.ExpiresAt)
	require.NotNil(t, resp.Contract)
	require.Equal(t, contractID.UUID(), resp.Contract.ID)

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assertNoExternalPaymentLeak(t, string(raw))
	require.Contains(t, string(raw), `"redirect_url"`)
	require.Contains(t, string(raw), `"expires_at"`)
	require.NotContains(t, string(raw), `"payment"`)
}

func TestToConfirmResponse_MerchantFundingOmitsRedirect(t *testing.T) {
	t.Parallel()

	resp := toConfirmResponse(checkoutsessionuc.ConfirmOutput{
		Session: model.CheckoutSession{
			ID:                   model.CheckoutSessionID(uuid.New()),
			Status:               model.VerifyPendingCheckoutSessionStatus,
			EvaluationGeneration: 1,
		},
		Contract: model.Contract{
			ID:     model.ContractID(uuid.New()),
			Status: model.ActiveContractStatus,
		},
		PaymentRequired: false,
	})

	require.False(t, resp.PaymentRequired)
	require.Empty(t, resp.RedirectURL)
	require.Empty(t, resp.ExpiresAt)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, resp.Status)

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assertNoExternalPaymentLeak(t, string(raw))
}

func TestConfirmRequestSchema_HasNoProviderCode(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(confirmRequest{EvaluationGeneration: 1})
	require.NoError(t, err)
	require.JSONEq(t, `{"expected_evaluation_generation":1}`, string(raw))
	assertNoExternalPaymentLeak(t, string(raw))
}

func TestToStatusResponse_EnrichedMerchantInquiry(t *testing.T) {
	t.Parallel()

	verifiedAt := time.Date(
		2026,
		10,
		5,
		10,
		30,
		12,
		0,
		time.UTC,
	)
	token := model.CheckoutSessionToken("cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	method := model.MerchantVerifiedCheckoutCompletionMethod
	raw, err := json.Marshal(toStatusResponse(checkoutsessionuc.GetPartnerStatusOutput{
		CheckoutSessionToken: token,
		MerchantOrderID:      "DAMZ-ORDER-1001",
		Status:               model.CompletedCheckoutSessionStatus,
		AmountMinor:          120_000_000,
		Currency:             model.Currency("IRR"),
		CompletedAt:          &verifiedAt,
		CompletionMethod:     &method,
		VerifiedAt:           &verifiedAt,
	}))
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, token.String(), decoded["checkout_session_token"])
	require.Equal(t, "DAMZ-ORDER-1001", decoded["merchant_order_id"])
	require.Equal(t, "completed", decoded["status"])
	require.EqualValues(t, 120_000_000, decoded["amount_minor"])
	require.Equal(t, "IRR", decoded["currency"])
	require.Equal(t, "2026-10-05T10:30:12Z", decoded["completed_at"])
	require.Equal(t, "merchant_verified", decoded["completion_method"])
	require.Equal(t, "2026-10-05T10:30:12Z", decoded["verified_at"])
	require.NotContains(t, decoded, "available_credit_amount_minor")
	require.NotContains(t, decoded, "installments")
	require.NotContains(t, decoded, "offer")
	assertNoExternalPaymentLeak(t, string(raw))
}

func TestToStatusResponse_NonVerifiedOmitsVerifiedAt(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(toStatusResponse(checkoutsessionuc.GetPartnerStatusOutput{
		CheckoutSessionToken: model.CheckoutSessionToken("cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"),
		MerchantOrderID:      "ORDER-1",
		Status:               model.ProcessingCheckoutSessionStatus,
		AmountMinor:          1_000,
		Currency:             model.Currency("IRR"),
	}))
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.NotContains(t, decoded, "verified_at")
	require.NotContains(t, decoded, "verification_deadline_at")
	assertNoExternalPaymentLeak(t, string(raw))
}

func assertNoExternalPaymentLeak(t *testing.T, raw string) {
	t.Helper()

	forbidden := []string{
		"provider_code",
		"financial_payment_",
		"payment_intent_id",
		"payment_session_id",
		"invoice_id",
		"payment_link",
		"reused_idempotent_result",
		"financial_core",
	}
	for _, term := range forbidden {
		require.Falsef(
			t,
			strings.Contains(raw, term),
			"public JSON must not contain %q; got %s",
			term,
			raw,
		)
	}
}

func TestFinancingPlanProjectionDoesNotGuessFromCountOrPaymentAction(t *testing.T) {
	t.Parallel()

	one := model.FinancingPlanPresentation{
		Code: "first_plan", Version: 2, InstallmentCount: 6, InitialPaymentRequired: true,
	}
	two := model.FinancingPlanPresentation{
		Code: "second_plan", Version: 4, InstallmentCount: 6,
	}
	offer := checkoutprojection.Offer(checkoutsessionuc.Offer{
		Outcome: checkoutsessionuc.ApprovedOfferOutcome, FinancingPlan: one,
	})
	require.NotNil(t, offer.FinancingPlan)
	require.Equal(t, "first_plan", offer.FinancingPlan.Code)
	require.Equal(t, 2, offer.FinancingPlan.Version)
	require.True(t, offer.FinancingPlan.InitialPaymentRequired)
	require.Equal(t, 6, offer.FinancingPlan.InstallmentCount)

	other := checkoutprojection.FinancingPlan(two)
	require.NotNil(t, other)
	require.Equal(t, "second_plan", other.Code)
	require.Equal(t, 4, other.Version)
	require.False(t, other.InitialPaymentRequired)
	require.Equal(t, 6, other.InstallmentCount)

	legacy := checkoutprojection.Offer(checkoutsessionuc.Offer{
		Outcome: checkoutsessionuc.ApprovedOfferOutcome, CreditKind: model.PayNextMonthCreditKind,
		InstallmentCount: 1,
	})
	require.Nil(t, legacy.FinancingPlan, "never fabricate an identity for a genuinely unversioned offer")
}

func TestHostedOfferResponse_DoesNotExposePaymentLinkOnlyFields(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(checkoutprojection.HostedOffer(checkoutsessionuc.Offer{
		Outcome:                         checkoutsessionuc.ApprovedOfferOutcome,
		AvailableCreditMinor:            250_000,
		CustomerFinancingFeeAmountMinor: 15,
		Installments: []checkoutsessionuc.OfferInstallment{{
			InstallmentOrder: 1, PrincipalAmountMinor: 1000, BaseFeeAmountMinor: 15, TotalAmountMinor: 1015,
		}},
	}))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "available_credit_amount_minor")
	require.NotContains(t, string(raw), "customer_financing_fee_amount_minor")
	require.NotContains(t, string(raw), "principal_amount_minor")
	require.NotContains(t, string(raw), "base_fee_amount_minor")
	require.Contains(t, string(raw), `"total_amount_minor":1015`)

	deny, err := json.Marshal(checkoutprojection.HostedOffer(checkoutsessionuc.Offer{
		Outcome: checkoutsessionuc.DeniedOfferOutcome,
		Reason: &checkoutsessionuc.CreditKindPreviewReason{
			Code: "CREDIT_NOT_ASSIGNED", MessageKey: "error.credit_not_assigned",
		},
	}))
	require.NoError(t, err)
	require.JSONEq(t, `{"outcome":"denied"}`, string(deny))
}
