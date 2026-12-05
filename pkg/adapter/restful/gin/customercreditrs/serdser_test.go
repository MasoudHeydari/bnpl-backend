package customercreditrs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
)

func TestToCreditSummaryResponse_NotAssigned_StatusOnly(t *testing.T) {
	t.Parallel()

	got := toCreditSummaryResponse(customercredituc.Output{
		AvailableAmountMinor: 0,
		Currency:             model.IRRCurrency,
		Status:               customercredituc.SummaryStatusNotAssigned,
	})

	require.Equal(t, customercredituc.SummaryStatusNotAssigned, got.Status)
	require.Nil(t, got.AvailableAmountMinor)
	require.Empty(t, got.Currency)
	require.Nil(t, got.ExpiresAt)

	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{"status":"not_assigned","credit_usage":{"status":"unavailable"},"purchase_allowed":false}`, string(raw))
}

func TestToCreditSummaryResponse_Expired_StatusAndExpiresAtOnly(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(
		2025,
		8,
		9,
		11,
		22,
		41,
		952000000,
		time.FixedZone("IRST", 3*3600+1800),
	)
	limitStatus := model.ExpiredCreditAccountStatus

	got := toCreditSummaryResponse(customercredituc.Output{
		AvailableAmountMinor: 0,
		Currency:             model.IRRCurrency,
		Status:               customercredituc.SummaryStatusExpired,
		LimitStatus:          &limitStatus,
		ExpiresAt:            &expiresAt,
	})

	require.Equal(t, customercredituc.SummaryStatusExpired, got.Status)
	require.Equal(t, &expiresAt, got.ExpiresAt)
	require.Nil(t, got.AvailableAmountMinor)
	require.Empty(t, got.Currency)

	raw, err := json.Marshal(got)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "expired", decoded["status"])
	require.Contains(t, decoded, "expires_at")
	require.NotContains(t, decoded, "valid_from")
	require.NotContains(t, decoded, "limit_amount_minor")
	require.NotContains(t, decoded, "used_amount_minor")
	require.NotContains(t, decoded, "available_amount_minor")
	require.NotContains(t, decoded, "currency")
	require.NotContains(t, decoded, "limit_status")
	require.NotContains(t, decoded, "updated_at")
}

func TestToCreditSummaryResponse_Active_IncludesLimitAndAvailableAmount(t *testing.T) {
	t.Parallel()

	got := toCreditSummaryResponse(customercredituc.Output{
		LimitAmountMinor:       90_000_000,
		OutstandingAmountMinor: 86_000_000,
		RemainingAmountMinor:   4_000_000,
		AvailableAmountMinor:   4_000_000,
		SpendableAmountMinor:   4_000_000,
		PurchaseAllowed:        true,
		Currency:               model.IRRCurrency,
		Status:                 customercredituc.SummaryStatusActive,
	})

	require.Equal(t, customercredituc.SummaryStatusActive, got.Status)
	require.NotNil(t, got.LimitAmountMinor)
	require.Equal(t, uint64(90_000_000), *got.LimitAmountMinor)
	require.NotNil(t, got.AvailableAmountMinor)
	require.Equal(t, uint64(4_000_000), *got.AvailableAmountMinor)
	require.Equal(t, model.IRRCurrency, got.Currency)

	raw, err := json.Marshal(got)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, float64(90_000_000), decoded["limit_amount_minor"])
	require.Equal(t, float64(86_000_000), decoded["outstanding_amount_minor"])
	require.Equal(t, float64(4_000_000), decoded["remaining_amount_minor"])
	require.Equal(t, float64(4_000_000), decoded["available_amount_minor"])
	require.Equal(t, float64(4_000_000), decoded["spendable_amount_minor"])
	require.Equal(t, true, decoded["purchase_allowed"])
	require.NotContains(t, decoded, "valid_from")
	require.NotContains(t, decoded, "used_amount_minor")
}

func TestRestrictedCreditUsageHasSeparatePublicRepresentation(t *testing.T) {
	got := toCreditSummaryResponse(customercredituc.Output{
		Status:                 customercredituc.SummaryStatusActive,
		LimitAmountMinor:       90_000_000,
		OutstandingAmountMinor: 90_000_000,
		RemainingAmountMinor:   0,
		AvailableAmountMinor:   0,
		SpendableAmountMinor:   0,
		PurchaseAllowed:        false,
		Currency:               model.IRRCurrency,
		CreditUsage: customercredituc.CreditUsage{
			Status: "restricted",
			Reason: "collections_default",
		},
	})
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"status":"active","limit_amount_minor":90000000,"outstanding_amount_minor":90000000,"remaining_amount_minor":0,"available_amount_minor":0,"spendable_amount_minor":0,"purchase_allowed":false,"currency":"IRR","credit_usage":{"status":"restricted","reason":"collections_default"}}`,
		string(raw),
	)
}
