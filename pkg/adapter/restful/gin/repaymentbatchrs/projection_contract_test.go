package repaymentbatchrs

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/google/uuid"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
	"github.com/stretchr/testify/require"
)

func TestBatchProjectionPreservesWireContract(t *testing.T) {
	row := repo.RepaymentBatchRow{ID: uuid.New(), Status: model.RepaymentBatchStatus("processing"), TotalAmountMinor: math.MaxUint64, Currency: model.Currency("IRR")}
	want, err := json.Marshal(statusResponse{ID: row.ID, Status: string(row.Status), TotalAmountMinor: row.TotalAmountMinor, Currency: string(row.Currency)})
	require.NoError(t, err)
	actual, err := json.Marshal(toStatusResponse(row))
	require.NoError(t, err)
	require.Equal(t, string(want), string(actual))
	require.Contains(t, string(actual), "18446744073709551615")
	for _, link := range []string{"", "https://example.test/opaque"} {
		result := extcollection.Result{PaymentLink: link}
		want, err := json.Marshal(startResponse{ID: row.ID, Status: string(result.Status), RedirectURL: link})
		require.NoError(t, err)
		actual, err := json.Marshal(toStartResponse(row.ID, result))
		require.NoError(t, err)
		require.Equal(t, string(want), string(actual))
	}
}

func TestBatchProjectionDistinguishesProviderAndAccounting(t *testing.T) {
	row := repo.RepaymentBatchRow{ID: uuid.New(), Status: model.AccountingPendingRepaymentBatchStatus, TotalAmountMinor: 1200, Currency: model.IRRCurrency}
	replacement := true
	out := toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{
		Batch: row, ProviderOutcome: extcollection.ProviderSucceeded, PostingOutcome: extcollection.PostingPending, ReplacementCreated: &replacement,
	})
	require.Equal(t, string(model.AccountingPendingRepaymentBatchStatus), out.Status)
	require.Equal(t, extcollection.ProviderSucceeded, out.ProviderOutcome)
	require.Equal(t, extcollection.PostingPending, out.PostingOutcome)
	require.Equal(t, &replacement, out.ReplacementCreated)
	require.Nil(t, out.SepRetry)

	out = toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{
		Batch: row, ProviderOutcome: extcollection.ProviderUnknown, PostingOutcome: extcollection.NotPosted, SelectionID: uuid.New(),
	})
	require.Equal(t, string(row.Status), out.Status)
	require.Equal(t, extcollection.ProviderUnknown, out.ProviderOutcome)
	require.NotNil(t, out.SepRetry)
	require.True(t, out.SepRetry.AdmissionRequired)
	require.True(t, out.SepRetry.CustomerConsentRequired)
	require.Len(t, out.SepRetry.Disclosures, 2)
}
