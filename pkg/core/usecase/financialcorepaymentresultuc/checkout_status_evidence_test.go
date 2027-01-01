package financialcorepaymentresultuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutStatusEvidenceCannotBecomeWrongTerminalOutcome(t *testing.T) {
	t.Parallel()

	previous, unrelated := uuid.NewString(), uuid.NewString()
	attempt := model.PaymentAttempt{FinancialPaymentAttemptID: &previous}
	legacy := extcheckoutpayment.GetPaymentStatusResult{Status: extcheckoutpayment.FailedPaymentStatus}
	require.NoError(t, validateCheckoutAttemptObservation(attempt, legacy), "existing authoritative status without candidate fields remains compatible")

	pending := extcheckoutpayment.ReconciliationRequiredAttemptFinality
	succeeded := extcheckoutpayment.SucceededRecordedAttemptFinality
	started := extcheckoutpayment.StartedAttemptStatus
	verified := extcheckoutpayment.SucceededAttemptStatus
	failed := extcheckoutpayment.FailedAttemptStatus
	for _, tc := range []struct {
		name string
		edit func(*extcheckoutpayment.GetPaymentStatusResult)
	}{
		{"unresolved finality", func(s *extcheckoutpayment.GetPaymentStatusResult) { s.AttemptFinality = &pending }},
		{"verified not accounted", func(s *extcheckoutpayment.GetPaymentStatusResult) { s.AttemptFinality = &succeeded }},
		{"successful attempt but processing", func(s *extcheckoutpayment.GetPaymentStatusResult) {
			s.SuccessfulAttemptID = &previous
			s.Status = extcheckoutpayment.ProcessingPaymentStatus
		}},
		{"other successful attempt", func(s *extcheckoutpayment.GetPaymentStatusResult) {
			s.Status = extcheckoutpayment.SucceededPaymentStatus
			s.SuccessfulAttemptID = &unrelated
		}},
		{"receipt belongs to historical attempt", func(s *extcheckoutpayment.GetPaymentStatusResult) {
			s.ReceiptFirstAccounting = &extcheckoutpayment.ReceiptFirstAccounting{AppliedPaymentAttemptID: unrelated}
		}},
		{"started lifecycle with terminal intent failure", func(s *extcheckoutpayment.GetPaymentStatusResult) { s.AttemptStatus = &started }},
		{"verified lifecycle with terminal intent failure", func(s *extcheckoutpayment.GetPaymentStatusResult) { s.AttemptStatus = &verified }},
		{"failed selected attempt with successful intent", func(s *extcheckoutpayment.GetPaymentStatusResult) {
			s.Status = extcheckoutpayment.SucceededPaymentStatus
			s.AttemptStatus = &failed
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := legacy
			tc.edit(&result)
			require.ErrorIs(t, validateCheckoutAttemptObservation(attempt, result), ErrPaymentStillInFlight)
		})
	}
	legacy.PaymentAttemptID = &unrelated
	require.True(t, cerr.IsCode(validateCheckoutAttemptObservation(attempt, legacy), cerr.CodeConflict))
	legacy.PaymentAttemptID = &previous
	require.NoError(t, validateCheckoutAttemptObservation(attempt, legacy))
	legacy.Status = extcheckoutpayment.SucceededPaymentStatus
	legacy.SuccessfulAttemptID = &previous
	legacy.AttemptStatus = &verified
	legacy.AttemptFinality = &succeeded
	require.NoError(t, validateCheckoutAttemptObservation(attempt, legacy))
}
