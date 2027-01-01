package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCheckoutSEPUnresolvedEvidenceNeverTreatsIntegrityConflictAsRetry(t *testing.T) {
	t.Parallel()
	intent, attemptID, obligation := "intent", "attempt", "obligation"
	attempt := PaymentAttempt{Purpose: CheckoutFirstInstallmentFinancialCorePaymentPurpose, State: SubmittedPaymentAttemptState,
		FinancialPaymentIntentID: &intent, FinancialPaymentAttemptID: &attemptID, FinancialCollectionObligationID: &obligation}
	require.True(t, CheckoutSEPPredecessorHasUnresolvedEvidence(attempt))
	unknown := FinancialCoreStatusStillUnknownPaymentReconciliationReason
	conflict := PaymentReferenceMismatchPaymentReconciliationReason
	now := time.Now()
	for _, tc := range []struct {
		name    string
		mutate  func(*PaymentAttempt)
		allowed bool
	}{
		{"unknown reconciliation", func(a *PaymentAttempt) {
			a.State = ReconciliationRequiredPaymentAttemptState
			a.ReconciliationReason = &unknown
		}, true},
		{"missing reason", func(a *PaymentAttempt) { a.State = ReconciliationRequiredPaymentAttemptState }, false},
		{"identity conflict", func(a *PaymentAttempt) {
			a.State = ReconciliationRequiredPaymentAttemptState
			a.ReconciliationReason = &conflict
		}, false},
		{"manual review", func(a *PaymentAttempt) { a.State = ManualReviewRequiredPaymentAttemptState }, false},
		{"already resolved", func(a *PaymentAttempt) { a.FinancialOutcomeResolved = true }, false},
		{"positive payment", func(a *PaymentAttempt) { a.FinancialPaidAt = &now }, false},
		{"applied", func(a *PaymentAttempt) { a.AppliedAt = &now }, false},
		{"missing attempt", func(a *PaymentAttempt) { a.FinancialPaymentAttemptID = nil }, false},
		{"succeeded", func(a *PaymentAttempt) { a.State = SucceededPaymentAttemptState }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := attempt
			tc.mutate(&changed)
			require.Equal(t, tc.allowed, CheckoutSEPPredecessorHasUnresolvedEvidence(changed))
		})
	}
}

func TestCheckoutSEPHistoryBlocksLocalTerminationUntilEveryPriorOutcomeResolved(t *testing.T) {
	t.Parallel()
	admission := uuid.New()
	old := PaymentAttempt{ID: PaymentAttemptID(uuid.New()), Purpose: CheckoutFirstInstallmentFinancialCorePaymentPurpose, State: SubmittedPaymentAttemptState, ClosedBySepAdmissionCommandID: &admission}
	current := PaymentAttempt{ID: PaymentAttemptID(uuid.New()), Purpose: CheckoutFirstInstallmentFinancialCorePaymentPurpose, State: FailedPaymentAttemptState, FinancialOutcomeResolved: true, ReplacementSepAdmissionCommandID: &admission}
	require.True(t, CheckoutSEPHistoryBlocksLocalTermination(current, []PaymentAttempt{old, current}))
	old.State = FailedPaymentAttemptState
	old.FinancialOutcomeResolved = true
	require.False(t, CheckoutSEPHistoryBlocksLocalTermination(current, []PaymentAttempt{old, current}))
	now := time.Now()
	old.FinancialPaidAt = &now
	require.True(t, CheckoutSEPHistoryBlocksLocalTermination(current, []PaymentAttempt{old, current}))
}
