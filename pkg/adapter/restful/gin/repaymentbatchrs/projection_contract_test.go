package repaymentbatchrs

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
	"github.com/stretchr/testify/require"
)

func TestPaymentProjectionPreservesWireContract(t *testing.T) {
	row := repo.RepaymentBatchRow{ID: uuid.New(), Status: model.RequiresActionRepaymentBatchStatus, TotalAmountMinor: ^uint64(0), Currency: model.IRRCurrency}
	actual, err := json.Marshal(toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{Batch: row, RedirectURL: "https://example.test/opaque"}))
	require.NoError(t, err)
	require.Contains(t, string(actual), `"payment":{`)
	require.Contains(t, string(actual), `"id":"`+row.ID.String()+`"`)
	require.Contains(t, string(actual), `"amount_minor":18446744073709551615`)
	require.Contains(t, string(actual), `"status":"requires_customer_action"`)
	require.Contains(t, string(actual), `"next_action":"resume_payment"`)
	require.NotContains(t, string(actual), "collection_payment_id")
	require.NotContains(t, string(actual), "payment_attempt_id")
	absent := toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{Batch: row})
	require.Equal(t, "processing", absent.Payment.Status)
	require.Empty(t, absent.Payment.RedirectURL)
}

func TestBatchProjectionDistinguishesProviderAndAccounting(t *testing.T) {
	row := repo.RepaymentBatchRow{ID: uuid.New(), Status: model.AccountingPendingRepaymentBatchStatus, TotalAmountMinor: 1200, Currency: model.IRRCurrency}
	replacement := true
	out := toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{
		Batch: row, ProviderOutcome: extcollection.ProviderSucceeded, PostingOutcome: extcollection.PostingPending, ReplacementCreated: &replacement,
	})
	require.Equal(t, "processing", out.Payment.Status)
	require.Equal(t, extcollection.ProviderSucceeded, out.ProviderOutcome)
	require.Equal(t, extcollection.PostingPending, out.PostingOutcome)
	require.Equal(t, &replacement, out.ReplacementCreated)
	require.Nil(t, out.SepRetry)

	out = toCustomerPaymentResponse(context.Background(), repaymentbatchuc.CustomerPaymentObservation{
		Batch: row, ProviderOutcome: extcollection.ProviderUnknown, PostingOutcome: extcollection.NotPosted, SelectionID: uuid.New(),
	})
	require.Equal(t, "processing", out.Payment.Status)
	require.Equal(t, extcollection.ProviderUnknown, out.ProviderOutcome)
	require.NotNil(t, out.SepRetry)
	require.True(t, out.SepRetry.AdmissionRequired)
	require.True(t, out.SepRetry.CustomerConsentRequired)
	require.Len(t, out.SepRetry.Disclosures, 2)
}
