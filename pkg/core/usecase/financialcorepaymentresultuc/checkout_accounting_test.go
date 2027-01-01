package financialcorepaymentresultuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutAccountingInputUsesAppliedLocatorNotHistoricalOutcome(t *testing.T) {
	t.Parallel()
	selectedIntent, selectedProvider := uuid.NewString(), uuid.NewString()
	selected := model.PaymentAttempt{
		ID: model.PaymentAttemptID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		FinancialPaymentIntentID: &selectedIntent, FinancialPaymentAttemptID: &selectedProvider,
	}
	at := time.Now().UTC()
	proof := extcheckoutpayment.ReceiptFirstAccounting{
		ReceiptID: uuid.NewString(), AppliedPaymentIntentID: uuid.NewString(), AppliedPaymentAttemptID: uuid.NewString(),
		AmountMinor: 5000, Currency: model.IRRCurrency, AccountedAt: at,
	}
	// An earlier Kafka hint need not be current or financially truthful.
	input := ProcessInput{PaymentIntentID: selectedIntent, PaymentAttemptID: selectedProvider, RawPayload: json.RawMessage(`{"hint":"pending"}`),
		EventOccurredAt: at.Add(-time.Hour), PaymentStatus: model.FailedFinancialPaymentResultStatus, PaidAmountMinor: 1}
	status := extcheckoutpayment.GetPaymentStatusResult{PaymentIntentID: selectedIntent, PaymentAttemptID: &selectedProvider, Status: extcheckoutpayment.ProcessingPaymentStatus,
		ReceiptFirstAccounting: &proof}
	out, err := checkoutAccountingInput(input, selected, status)
	require.NoError(t, err)
	require.Equal(t, proof.AppliedPaymentIntentID, out.PaymentIntentID)
	require.Equal(t, proof.AppliedPaymentAttemptID, out.PaymentAttemptID)
	require.Equal(t, uint64(5000), out.PaidAmountMinor)
	require.Equal(t, at, out.PaidAt)
	require.Equal(t, model.SucceededFinancialPaymentResultStatus, out.PaymentStatus)
	require.Equal(t, extcheckoutpayment.ProcessingPaymentStatus, status.Status)
	require.Equal(t, selectedProvider, out.reportedCheckoutIdentity().attempt)
	require.NoError(t, validatePaymentResultTemporalInput(out, at), "the accounting result can post after its wake-up event")
	require.Contains(t, string(out.RawPayload), proof.ReceiptID)
	require.Contains(t, string(out.RawPayload), selectedIntent)
	require.Contains(t, string(out.RawPayload), "reported_event")

	invalid := proof
	invalid.AmountMinor = 0
	status.ReceiptFirstAccounting = &invalid
	_, err = checkoutAccountingInput(input, selected, status)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	status.ReceiptFirstAccounting = &proof
	unrelated := uuid.NewString()
	status.PaymentAttemptID = &unrelated
	_, err = checkoutAccountingInput(input, selected, status)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestCheckoutAccountingLineageRejectsDifferentDebtAndUnadmittedRetry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	debt := uuid.NewString()
	a := model.PaymentAttempt{ID: model.PaymentAttemptID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		InstallmentID: model.InstallmentID(uuid.New()), Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		AmountMinor: 5000, Currency: model.IRRCurrency, FinancialCollectionObligationID: &debt}
	b := a
	b.ID = model.PaymentAttemptID(uuid.New())
	b.RetryOfAttemptID = &a.ID
	q := mock.NewPaymentAttemptTxQueryer(t)
	require.True(t, cerr.IsCode(requireCheckoutAccountingLineage(ctx, q, a, b), cerr.CodeConflict), "ordinary retry is not SEP admission")
	grant := uuid.New()
	a.ClosedBySepAdmissionCommandID = &grant
	b.ReplacementSepAdmissionCommandID = &grant
	q.EXPECT().GetByIDWithItems(ctx, a.ID).Return(a, nil).Twice()
	require.NoError(t, requireCheckoutAccountingLineage(ctx, q, a, b))
	require.NoError(t, requireCheckoutAccountingLineage(ctx, q, b, a))
	for _, tc := range []struct {
		name   string
		change func(*model.PaymentAttempt)
	}{
		{"foreign contract", func(v *model.PaymentAttempt) { v.ContractID = model.ContractID(uuid.New()) }},
		{"foreign installment", func(v *model.PaymentAttempt) { v.InstallmentID = model.InstallmentID(uuid.New()) }},
		{"changed amount", func(v *model.PaymentAttempt) { v.AmountMinor++ }},
		{"changed currency", func(v *model.PaymentAttempt) { v.Currency = model.Currency("USD") }},
		{"changed obligation", func(v *model.PaymentAttempt) { other := uuid.NewString(); v.FinancialCollectionObligationID = &other }},
		{"missing obligation", func(v *model.PaymentAttempt) { v.FinancialCollectionObligationID = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := b
			tc.change(&changed)
			require.True(t, cerr.IsCode(requireCheckoutAccountingLineage(ctx, q, a, changed), cerr.CodeConflict))
		})
	}
}
