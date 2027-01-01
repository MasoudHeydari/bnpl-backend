package installmentpaymentrs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

func TestToCollectionResponse_HidesFinancialCoreIDs(t *testing.T) {
	t.Parallel()
	collectionID := uuid.New()
	installmentID := model.InstallmentID(uuid.New())
	remote := "fpi_secret"
	redirect := "https://pay.example/session/abc"
	raw, err := json.Marshal(toCollectionResponse(singlePaymentInput{
		InstallmentID: installmentID, Channel: model.GatewayPaymentChannel,
	}, repaymentbatchuc.CustomerPaymentObservation{
		Batch: repo.RepaymentBatchRow{
			ID: collectionID, TotalAmountMinor: 25_000_000, Currency: model.Currency("IRR"),
			Status: model.PreparedRepaymentBatchStatus, FinancialCollectionPaymentID: &remote,
		},
		RedirectURL: redirect,
	}))
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, collectionID.String(), decoded["collection_id"])
	require.Equal(t, installmentID.String(), decoded["installment_id"])
	require.Equal(t, redirect, decoded["redirect_url"])
	require.Equal(t, "gateway", decoded["payment_channel"])
	require.NotContains(t, decoded, "channel")
	require.NotContains(t, string(raw), remote)
	for _, term := range []string{"provider_code", "financial_payment_", "payment_intent_id", "payment_session_id", "invoice_id", "payment_attempt", "financial_collection_payment_id"} {
		require.Falsef(t, strings.Contains(string(raw), term), "public JSON must not contain %q", term)
	}
}

func TestCreatePaymentAttemptRequest_HasNoProviderCode(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(createPaymentAttemptRequest{Channel: "gateway"})
	require.NoError(t, err)
	require.JSONEq(t, `{"payment_channel":"gateway"}`, string(raw))
}
