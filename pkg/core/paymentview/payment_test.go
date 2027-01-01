package paymentview

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutLogicalPaymentKeepsIdentityAcrossAttempts(t *testing.T) {
	contract := model.ContractID(uuid.New())
	attempt := model.PaymentAttempt{ID: model.PaymentAttemptID(uuid.New()), ContractID: contract, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, AmountMinor: 100, Currency: model.IRRCurrency, State: model.CreatedPaymentAttemptState}
	first := Checkout(contract, attempt)
	require.NotNil(t, first)
	require.NotEqual(t, attempt.ID.UUID(), first.ID)
	require.NotEqual(t, contract.UUID(), first.ID)
	expires := time.Now().Add(time.Hour)
	action := first.WithAction("https://provider.test/session", &expires)
	require.Equal(t, RequiresCustomerAction, action.Status)
	require.Equal(t, ResumePayment, action.NextAction)
	require.Empty(t, first.WithAction("https://user:secret@provider.test", &expires).RedirectURL)
	require.Empty(t, first.WithAction("javascript:alert(1)", &expires).RedirectURL)
	attempt.ID = model.PaymentAttemptID(uuid.New())
	attempt.State = model.FailedPaymentAttemptState
	require.Equal(t, Processing, Checkout(contract, attempt).Status, "unresolved failure is not definitive")
	attempt.FinancialOutcomeResolved = true
	failed := Checkout(contract, attempt)
	require.Equal(t, first.ID, failed.ID)
	require.Equal(t, Failed, failed.Status)
	require.Equal(t, ReviewRetry, failed.NextAction)
	require.Empty(t, failed.WithAction("https://provider.test/stale", &expires).RedirectURL)
	attempt.State = model.SucceededPaymentAttemptState
	require.Equal(t, Succeeded, Checkout(contract, attempt).Status)
	attempt.AmountMinor = 0
	require.Nil(t, Checkout(contract, attempt))
	require.Nil(t, Checkout(contract, model.PaymentAttempt{}))
}

func TestCollectionStatusDoesNotConflateProviderActionWithPosting(t *testing.T) {
	id := uuid.New()
	p := Collection(id, 100, model.IRRCurrency, model.RequiresActionRepaymentBatchStatus, nil)
	require.Equal(t, Processing, p.Status)
	p = p.WithAction("https://provider.test/session", nil)
	require.Equal(t, RequiresCustomerAction, p.Status)
	posted := Collection(id, 100, model.IRRCurrency, model.PostedRepaymentBatchStatus, nil)
	require.Equal(t, Succeeded, posted.Status)
	require.Empty(t, posted.WithAction("https://provider.test/stale", nil).RedirectURL)
}
