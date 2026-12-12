package merchantrs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

func TestHistoricalSaleProjectionSeparatesSaleFromDebt(t *testing.T) {
	t.Parallel()

	completedAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	resp := toSaleResponses(merchantuc.ListSalesOutput{Sales: []merchantuc.Sale{{
		PurchaseChannel:      model.PaymentLinkPurchaseChannel,
		Status:               model.CompletedContractStatus,
		RequestedAmountMinor: 100_000,
		CheckoutCompletedAt:  completedAt,
		CompletionMethod:     model.AutomaticCheckoutCompletionMethod,
	}}})
	require.Len(t, resp, 1)

	var row map[string]any
	encoded, err := json.Marshal(resp[0])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &row))
	require.Equal(t, "completed", row["status"])
	require.Equal(t, "automatic", row["completion_method"])
	require.Equal(t, "payment_link", row["purchase_channel"])
	require.Equal(t, completedAt.Format(time.RFC3339), row["checkout_completed_at"])
	require.EqualValues(t, 100_000, row["requested_amount_minor"])
	require.EqualValues(t, 0, row["remaining_principal_amount_minor"])
	require.NotContains(t, row, "public_token")
}
