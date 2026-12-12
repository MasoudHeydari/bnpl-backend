package checkoutlifecycle

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewEvent_CompletedIncludesCommercialFields(t *testing.T) {
	t.Parallel()

	completedAt := time.Date(
		2026,
		10,
		5,
		10,
		30,
		12,
		0,
		time.UTC,
	)
	event, err := NewEvent(
		"session:bnpl.checkout.completed.v1:completed",
		EventTypeCompleted,
		completedAt,
		EventData{
			CheckoutSessionID:  "cs_" + strings.Repeat("a", 64),
			MerchantOrderID:    "DAMZ-ORDER-1001",
			ExternalMerchantID: "22222222-2222-2222-2222-222222222222",
			Status:             "completed",
			AmountMinor:        120_000_000,
			Currency:           "IRR",
			CompletedAt:        &completedAt,
			CompletionMethod:   "merchant_verified",
			MerchantState:      "cart-42",
		},
	)
	require.NoError(t, err)

	raw, err := json.Marshal(event)
	require.NoError(t, err)

	require.Contains(t, string(raw), `"amount_minor":120000000`)
	require.Contains(t, string(raw), `"currency":"IRR"`)
	require.Contains(t, string(raw), `"completed_at":"2026-10-05T10:30:12Z"`)
	require.Contains(t, string(raw), `"completion_method":"merchant_verified"`)

	for _, term := range []string{
		"provider_code",
		"financial_payment_",
		"payment_intent_id",
		"payment_session_id",
		"invoice_id",
		"available_credit",
		"installment",
		"x-notification-caller",
	} {
		require.Falsef(t, strings.Contains(string(raw), term), "payload must not contain %q", term)
	}
}

func TestNewEvent_CanceledOmitsCompletedAt(t *testing.T) {
	t.Parallel()

	event, err := NewEvent(
		"session:bnpl.checkout.canceled.v1:canceled",
		EventTypeCanceled,
		time.Date(
			2026,
			10,
			5,
			10,
			30,
			12,
			0,
			time.UTC,
		),
		EventData{
			CheckoutSessionID:  "cs_" + strings.Repeat("a", 64),
			MerchantOrderID:    "DAMZ-ORDER-1001",
			ExternalMerchantID: "22222222-2222-2222-2222-222222222222",
			Status:             "canceled",
			AmountMinor:        120_000_000,
			Currency:           "IRR",
		},
	)
	require.NoError(t, err)

	raw, err := json.Marshal(event)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "verified_at")
	require.NotContains(t, string(raw), "completed_at")
	require.Contains(t, string(raw), `"amount_minor":120000000`)
}
