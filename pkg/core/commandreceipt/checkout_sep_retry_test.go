package commandreceipt

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func checkoutSepRetryFixture() (CheckoutSepRetryIntent, model.PaymentAttempt, model.SepRetryAdmission) {
	customer := model.CustomerID(uuid.New())
	obligation, intentID, attemptID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	attempt := model.PaymentAttempt{
		ID: model.PaymentAttemptID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		InstallmentID: model.InstallmentID(uuid.New()), AmountMinor: 10000, Currency: model.IRRCurrency,
		Purpose:                         model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		FinancialCollectionObligationID: &obligation, FinancialPaymentIntentID: &intentID, FinancialPaymentAttemptID: &attemptID,
		State: model.ReconciliationRequiredPaymentAttemptState,
	}
	buyerCommandID := uuid.New()
	intent := CheckoutSepRetryIntent{
		ClientCommandID: buyerCommandID,
		CustomerID:      customer, ContractID: attempt.ContractID, InstallmentID: attempt.InstallmentID,
		PredecessorID: attempt.ID, CollectionObligationID: obligation, PreviousIntentID: intentID, PreviousAttemptID: attemptID,
		AmountMinor: attempt.AmountMinor, Currency: attempt.Currency,
		Consent: model.SepRetryConsent{
			OperationID: CheckoutSepRetryAdmissionCommandID(attempt.ID, buyerCommandID),
			Mode:        model.SepRetryUnresolvedAfterWindow, DisclosureVersion: "sep-unknown-after-window-v1",
			EvidenceSHA256: strings.Repeat("a", 64), Confirmed: true,
		},
	}
	admission := model.SepRetryAdmission{
		ID: uuid.NewString(), PreviousPaymentAttemptID: attemptID, AcceptedAt: time.Now().UTC(),
		Mode: intent.Consent.Mode, Status: model.SepRetryRecordedUnconsumed,
	}
	return intent, attempt, admission
}

func TestCheckoutSepRetryBindsEconomicAndTechnicalIdentity(t *testing.T) {
	t.Parallel()

	intent, attempt, _ := checkoutSepRetryFixture()
	require.NoError(t, intent.ValidatePredecessor(intent.CustomerID, attempt))
	require.False(t, attempt.FinancialOutcomeResolved)
	require.True(t, attempt.BlocksNewPaymentAttempt(), "identity evidence must not resolve the old payment")

	for _, tc := range []struct {
		name string
		edit func(*CheckoutSepRetryIntent)
	}{
		{"customer", func(i *CheckoutSepRetryIntent) { i.CustomerID = model.CustomerID(uuid.New()) }},
		{"contract", func(i *CheckoutSepRetryIntent) { i.ContractID = model.ContractID(uuid.New()) }},
		{"installment", func(i *CheckoutSepRetryIntent) { i.InstallmentID = model.InstallmentID(uuid.New()) }},
		{"predecessor", func(i *CheckoutSepRetryIntent) { i.PredecessorID = model.PaymentAttemptID(uuid.New()) }},
		{"obligation", func(i *CheckoutSepRetryIntent) { i.CollectionObligationID = uuid.NewString() }},
		{"intent", func(i *CheckoutSepRetryIntent) { i.PreviousIntentID = uuid.NewString() }},
		{"attempt", func(i *CheckoutSepRetryIntent) { i.PreviousAttemptID = uuid.NewString() }},
		{"amount", func(i *CheckoutSepRetryIntent) { i.AmountMinor++ }},
		{"currency", func(i *CheckoutSepRetryIntent) { i.Currency = model.USDCurrency }},
		{"operation", func(i *CheckoutSepRetryIntent) { i.Consent.OperationID = uuid.New() }},
		{"consent", func(i *CheckoutSepRetryIntent) { i.Consent.Confirmed = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := intent
			tc.edit(&changed)
			require.Error(t, changed.ValidatePredecessor(intent.CustomerID, attempt))
		})
	}

	attempt.Purpose = model.InstallmentRepaymentFinancialCorePaymentPurpose
	require.Error(t, intent.ValidatePredecessor(intent.CustomerID, attempt))
}

func TestCheckoutSepRetryPrerequisiteBindsExactReceipt(t *testing.T) {
	t.Parallel()

	intent, _, admission := checkoutSepRetryFixture()
	rawIntent, err := json.Marshal(intent)
	require.NoError(t, err)
	result, err := json.Marshal(admission)
	require.NoError(t, err)
	fingerprint, err := Fingerprint(intent)
	require.NoError(t, err)
	row := repo.FinancialCommandExecution{
		CommandID: intent.Consent.OperationID, Operation: CheckoutSepRetryAdmissionOperation,
		ImmutableInput: rawIntent, Fingerprint: fingerprint, Status: repo.FinancialCommandSucceeded, Result: result,
	}
	guard := CheckoutSepRetryPrerequisite(intent, admission.ID)
	require.NoError(t, guard.Validate(row))
	require.Error(t, CheckoutSepRetryPrerequisite(intent, uuid.NewString()).Validate(row))

	changed := intent
	changed.Consent.EvidenceSHA256 = strings.Repeat("b", 64)
	require.Error(t, CheckoutSepRetryPrerequisite(changed, admission.ID).Validate(row))

	replacementIntent, replacementAttempt := uuid.NewString(), uuid.NewString()
	admission.Status = model.SepRetryConsumed
	admission.ReplacementPaymentIntentID = &replacementIntent
	admission.ReplacementPaymentAttemptID = &replacementAttempt
	row.Result, err = json.Marshal(admission)
	require.NoError(t, err)
	require.Error(t, guard.Validate(row), "a consumed grant cannot authorize a new replacement")
}
