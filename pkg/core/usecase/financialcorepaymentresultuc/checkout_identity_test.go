package financialcorepaymentresultuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestResolveCheckoutPaymentIdentity(t *testing.T) {
	t.Parallel()

	const intent = "pi-1"
	id := model.ContractID(uuid.New())
	contract := model.Contract{
		ID:                        id,
		FinancialPaymentIntentID:  stringPtr(intent),
		FinancialInvoiceID:        stringPtr("invoice-1"),
		FinancialPaymentSessionID: stringPtr("session-1"),
		FinancialPaymentAttemptID: stringPtr("provider-attempt-1"),
	}
	attempt := model.PaymentAttempt{
		ContractID:                id,
		FinancialPaymentIntentID:  stringPtr(intent),
		FinancialPaymentSessionID: stringPtr("session-1"),
		FinancialPaymentAttemptID: stringPtr("provider-attempt-1"),
	}

	t.Run("get-only recovery uses stored identifiers", func(t *testing.T) {
		t.Parallel()

		identity, err := resolveCheckoutPaymentIdentity(ProcessInput{
			EventType:       PaymentStatusRecoveryEventType,
			PaymentIntentID: intent,
		}, attempt, contract)
		require.NoError(t, err)
		require.Equal(t, checkoutPaymentIdentity{
			invoice: "invoice-1",
			session: "session-1",
			attempt: "provider-attempt-1",
		}, identity)
	})

	for _, test := range []struct {
		name  string
		alter func(*ProcessInput, *model.PaymentAttempt, *model.Contract)
	}{
		{"event invoice mismatch", func(input *ProcessInput, _ *model.PaymentAttempt, _ *model.Contract) {
			input.InvoiceID = "another-invoice"
		}},
		{"event session mismatch", func(input *ProcessInput, _ *model.PaymentAttempt, _ *model.Contract) {
			input.PaymentSessionID = "another-session"
		}},
		{"event provider attempt mismatch", func(input *ProcessInput, _ *model.PaymentAttempt, _ *model.Contract) {
			input.PaymentAttemptID = "another-attempt"
		}},
		{"stored session mismatch", func(_ *ProcessInput, attempt *model.PaymentAttempt, _ *model.Contract) {
			attempt.FinancialPaymentSessionID = stringPtr("different-stored-session")
		}},
		{"stale contract snapshot", func(_ *ProcessInput, _ *model.PaymentAttempt, contract *model.Contract) {
			contract.FinancialPaymentIntentID = stringPtr("older-intent")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			input := ProcessInput{EventType: PaymentStatusRecoveryEventType, PaymentIntentID: intent}
			testAttempt, testContract := attempt, contract
			test.alter(&input, &testAttempt, &testContract)
			identity, err := resolveCheckoutPaymentIdentity(input, testAttempt, testContract)
			require.True(t, cerr.IsCode(err, cerr.CodeConflict))
			require.Zero(t, identity)
		})
	}

	t.Run("missing stored identifiers are not guessed", func(t *testing.T) {
		t.Parallel()

		missingContract := contract
		missingContract.FinancialInvoiceID = nil
		missingContract.FinancialPaymentSessionID = nil
		missingAttempt := attempt
		missingAttempt.FinancialPaymentSessionID = nil
		identity, err := resolveCheckoutPaymentIdentity(ProcessInput{
			EventType:       PaymentStatusRecoveryEventType,
			PaymentIntentID: intent,
		}, missingAttempt, missingContract)
		require.NoError(t, err)
		require.Empty(t, identity.invoice)
		require.Empty(t, identity.session)
	})
}

func TestCheckoutRecoveryFingerprintExcludesPollTimeAndHydration(t *testing.T) {
	t.Parallel()

	uc := &UseCase{fingerprintHasher: testFingerprintHasher()}
	purpose := model.CheckoutFirstInstallmentFinancialCorePaymentPurpose
	input := ProcessInput{
		EventID:         "recovery",
		EventType:       PaymentStatusRecoveryEventType,
		EventVersion:    paymentStatusRecoveryEventVersion,
		SourceService:   PaymentStatusRecoverySourceService,
		PaymentIntentID: "pi-1",
		PaymentStatus:   model.SucceededFinancialPaymentResultStatus,
		PaidAmountMinor: 100,
		Currency:        model.IRRCurrency,
		PaidAt:          time.Unix(60, 0).UTC(),
		EventOccurredAt: time.Unix(70, 0).UTC(),
	}
	original, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)

	reported := input.reportedCheckoutIdentity()
	input.checkoutReportedIdentity = &reported
	input.applyCheckoutIdentity(checkoutPaymentIdentity{"invoice-1", "session-1", "attempt-1"})
	input.EventOccurredAt = input.EventOccurredAt.Add(time.Minute)
	replay, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)
	require.Equal(t, original, replay)

	input.PaidAmountMinor++
	conflict, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)
	require.NotEqual(t, original, conflict)
}

func TestCheckoutTerminalInboxFingerprintRetainsNonAuthoritativeEventEvidence(t *testing.T) {
	t.Parallel()

	uc := &UseCase{fingerprintHasher: testFingerprintHasher()}
	purpose := model.CheckoutFirstInstallmentFinancialCorePaymentPurpose
	input := ProcessInput{
		EventID:         "existing-kafka-event",
		EventType:       expectedPaymentResultEventType,
		EventVersion:    expectedPaymentResultEventVersion,
		SourceService:   expectedPaymentResultSourceService,
		PaymentIntentID: "pi-1",
		PaymentStatus:   model.FailedFinancialPaymentResultStatus,
		PaidAmountMinor: 100,
		Currency:        model.IRRCurrency,
		PaidAt:          time.Unix(60, 0).UTC(),
		EventOccurredAt: time.Unix(70, 0).UTC(),
	}
	old, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)

	input.checkoutReportedMoney = &checkoutReportedMoney{input.PaidAmountMinor, input.Currency, input.PaidAt}
	input.PaidAmountMinor = 0
	input.Currency = ""
	input.PaidAt = time.Time{}
	replay, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)
	require.Equal(t, old, replay)

	input.checkoutReportedMoney.amount++
	changed, err := uc.paymentResultPayloadFingerprint(input, purpose)
	require.NoError(t, err)
	require.NotEqual(t, old, changed)
}
