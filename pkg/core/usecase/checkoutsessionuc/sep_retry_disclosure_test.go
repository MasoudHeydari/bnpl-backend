package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutSepDisclosureCandidateIsNotFinancialAuthority(t *testing.T) {
	h := newHarness(t)
	provider, intent, previous, obligation := "sep", "intent", "previous", "obligation"
	attempt := model.PaymentAttempt{
		ID: model.PaymentAttemptID(uuid.New()), Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State: model.SubmittedPaymentAttemptState, ProviderCode: &provider, FinancialPaymentIntentID: &intent,
		FinancialPaymentAttemptID: &previous, FinancialCollectionObligationID: &obligation,
	}
	contract := model.Contract{Status: model.PaymentPendingContractStatus, PayableNowAmountMinor: 100, ExpiresAt: h.now.Add(time.Hour)}
	got, err := h.uc.checkoutSepDisclosureCandidate(h.ctx, contract, attempt, h.now)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, attempt.ID, *got)

	for _, tc := range []struct {
		name   string
		change func(*model.Contract, *model.PaymentAttempt)
	}{
		{"expired", func(c *model.Contract, _ *model.PaymentAttempt) { c.ExpiresAt = h.now }},
		{"resolved", func(_ *model.Contract, a *model.PaymentAttempt) { a.FinancialOutcomeResolved = true }},
		{"positive", func(_ *model.Contract, a *model.PaymentAttempt) { a.FinancialPositiveObservedAt = &h.now }},
		{"other_provider", func(_ *model.Contract, a *model.PaymentAttempt) { v := "other"; a.ProviderCode = &v }},
		{"pending_cancellation", func(c *model.Contract, _ *model.PaymentAttempt) { c.Status = model.CancelingContractStatus }},
		{"missing_exact_attempt", func(_ *model.Contract, a *model.PaymentAttempt) { a.FinancialPaymentAttemptID = nil }},
		{"already_admitted", func(_ *model.Contract, a *model.PaymentAttempt) {
			v := uuid.New()
			a.ClosedBySepAdmissionCommandID = &v
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, a := contract, attempt
			tc.change(&c, &a)
			got, err := h.uc.checkoutSepDisclosureCandidate(h.ctx, c, a, h.now)
			require.NoError(t, err)
			require.Nil(t, got)
		})
	}

	h.contracts.sepBlocked = map[model.PaymentAttemptID]bool{attempt.ID: true}
	got, err = h.uc.checkoutSepDisclosureCandidate(h.ctx, contract, attempt, h.now)
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestCheckoutSEPDisclosureAfterOldSessionExpiresBeforeContract(t *testing.T) {
	h := newHarness(t)
	provider, intent, previous, obligation := "sep", "intent", "previous", "obligation"
	oldExpiry := h.now.Add(-time.Minute)
	contract := model.Contract{
		Status: model.PaymentPendingContractStatus, PayableNowAmountMinor: 100,
		ExpiresAt: h.now.Add(time.Minute), FinancialPaymentExpiresAt: &oldExpiry,
	}
	attempt := model.PaymentAttempt{
		ID: model.PaymentAttemptID(uuid.New()), Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State: model.SubmittedPaymentAttemptState, ProviderCode: &provider, FinancialPaymentIntentID: &intent,
		FinancialPaymentAttemptID: &previous, FinancialCollectionObligationID: &obligation,
	}
	got, err := h.uc.checkoutSepDisclosureCandidate(h.ctx, contract, attempt, h.now)
	require.NoError(t, err)
	require.NotNil(t, got, "a candidate for explicit FC admission is not the old customer action")
	require.Equal(t, attempt.ID, *got)
	require.False(t, contract.AllowsCheckoutPaymentInitiationAt(h.now))
	contract.ExpiresAt = h.now
	got, err = h.uc.checkoutSepDisclosureCandidate(h.ctx, contract, attempt, h.now)
	require.NoError(t, err)
	require.Nil(t, got, "no extension of the original contract")
}
