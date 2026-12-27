package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestLinkedSessionExpiry_PartnerKeepsOpen(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	session := h.session(withContract(h.contractID), withExpiresAt(h.now.Add(-time.Second)))
	h.expectPool(1, 0)
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{ID: session.MerchantProfileID}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	out, err := h.uc.GetPartnerStatus(h.ctx, GetPartnerStatusInput{CheckoutSessionToken: h.publicToken, ExternalMerchantID: h.merchantID, MerchantOutletID: h.branchID})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, out.Status)
}

func TestLinkedSessionExpiry_RetryOTPBeforePaymentDeadline(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.expectPool(1, 1)
	session := h.session(withStatus(model.OpenCheckoutSessionStatus), withContract(h.contractID), withExpiresAt(h.now.Add(-time.Second)))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{ID: h.merchantPID, DisplayName: "Shop"}, nil).Once()
	h.sessionTx.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	created := h.createdContract(true)
	attempt := created.PaymentAttempt
	attempt.State = model.FailedPaymentAttemptState
	attempt.FinancialOutcomeResolved = true
	h.expectOTPContinuationDepsWithAttempt(session, created.Contract, attempt)
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	got, err := h.uc.RequestExternalOTP(h.ctx, RequestExternalOTPInput{Token: h.publicToken, EvaluationGeneration: 1})
	require.NoError(t, err)
	require.True(t, got.OTPSent)
	require.Len(t, h.notificationCalls, 1)
}

func TestLinkedSessionExpiry_TerminationRequiresResolvedMatchingPayment(t *testing.T) {
	for _, tc := range []struct {
		name     string
		state    model.PaymentAttemptState
		resolved bool
		matching bool
		safe     bool
	}{
		{"failed resolved", model.FailedPaymentAttemptState, true, true, true},
		{"canceled resolved", model.CanceledPaymentAttemptState, true, true, true},
		{"local cancel", model.CanceledPaymentAttemptState, false, true, false},
		{"mismatched intent", model.FailedPaymentAttemptState, true, false, false},
		{"submitted", model.SubmittedPaymentAttemptState, false, true, false},
		{"expired", model.ExpiredPaymentAttemptState, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			session := h.session(withContract(h.contractID))
			contract := h.createdContract(true).Contract
			intent := "pi_original"
			attemptIntent := intent
			if !tc.matching {
				attemptIntent = "pi_other"
			}
			contract.FinancialPaymentIntentID = &intent
			attempt := model.PaymentAttempt{ID: h.attemptID, State: tc.state, FinancialOutcomeResolved: tc.resolved, FinancialPaymentIntentID: &attemptIntent}
			h.contractTx.EXPECT().LockByID(h.ctx, h.contractID).Return(contract, nil).Once()
			h.attemptTx.EXPECT().GetByContractIDAndPurposeWithItems(h.ctx, h.contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose).Return(attempt, nil).Once()
			h.attemptTx.EXPECT().LockByIDWithItems(h.ctx, attempt.ID).Return(attempt, nil).Once()
			got, err := h.uc.evaluateSafeTerminationEvidence(h.ctx, h.tx, session)
			require.NoError(t, err)
			require.Equal(t, tc.safe, got.Safe)
		})
	}
}
