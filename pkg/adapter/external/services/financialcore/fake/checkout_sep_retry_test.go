//go:build development

package fake_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func sepAdmissionInput(command extcheckoutpayment.CreateCheckoutPaymentInput, previous extcheckoutpayment.CreateCheckoutPaymentResult, mode model.SepRetryMode) extcheckoutpayment.AdmitSepRetryInput {
	return extcheckoutpayment.AdmitSepRetryInput{
		SourceType: command.SourceType, SourceID: command.SourceID, SourceVersion: command.SourceVersion,
		PreviousPaymentIntentID: previous.PaymentIntentID, PreviousPaymentAttemptID: previous.PaymentAttemptID,
		Consent: model.SepRetryConsent{
			OperationID: uuid.New(), Mode: mode, DisclosureVersion: mode.DisclosureVersion(),
			EvidenceSHA256: strings.Repeat("a", 64), Confirmed: true,
		},
	}
}

func requireSepFailure(t *testing.T, err error, reason extcheckoutpayment.SepRetryFailureReason) {
	t.Helper()
	var failure *extcheckoutpayment.ClassifiedFailure
	require.ErrorAs(t, err, &failure)
	require.Equal(t, reason, failure.SepRetryReason)
}

func TestFakeSEPAdmissionAndExactReplacementNeverDispatched(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: "pending"}, &clk)
	require.NoError(t, err)
	_, command := checkoutCommands(t, client, clk.Now())
	command.ProviderCode = "sep"
	command.ProviderCodeFrozen = true
	old, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)
	admit := sepAdmissionInput(command, old, model.SepRetryNeverDispatched)

	_, err = client.AdmitSepRetry(ctx, admit)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryNotEligible)

	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	const peers = 12
	type admissionResult struct {
		value model.SepRetryAdmission
		err   error
	}
	results := make(chan admissionResult, peers)
	var group sync.WaitGroup
	for range peers {
		group.Go(func() {
			result, err := client.AdmitSepRetry(ctx, admit)
			results <- admissionResult{result, err}
		})
	}

	group.Wait()
	close(results)
	var admission model.SepRetryAdmission
	for result := range results {
		require.NoError(t, result.err)
		if admission.ID == "" {
			admission = result.value
		}
		require.Equal(t, admission, result.value)
	}
	require.NoError(t, admission.Validate(old.PaymentIntentID, old.PaymentAttemptID, admit.Consent.Mode))

	changed := admit
	changed.Consent.EvidenceSHA256 = strings.Repeat("b", 64)
	_, err = client.AdmitSepRetry(ctx, changed)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryOperationConflict)

	otherOperation := admit
	otherOperation.Consent.OperationID = uuid.New()
	_, err = client.AdmitSepRetry(ctx, otherOperation)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryNotEligible)

	newCommand := command
	newCommand.IdempotencyKey = uuid.NewString()
	_, err = client.CreateCheckoutPayment(ctx, newCommand)
	require.Error(t, err, "ordinary Create must not consume a recorded admission")

	replace := extcheckoutpayment.CreateSepReplacementCheckoutInput{
		Checkout: newCommand, PreviousPaymentIntentID: old.PaymentIntentID, AdmissionID: admission.ID, Mode: admit.Consent.Mode,
	}
	wrong := replace
	wrong.Checkout.AmountMinor++
	_, err = client.CreateSepReplacementCheckout(ctx, wrong)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryNotEligible)

	created, err := client.CreateSepReplacementCheckout(ctx, replace)
	require.NoError(t, err)
	require.NotEqual(t, old.PaymentIntentID, created.PaymentIntentID)
	require.NotEqual(t, old.PaymentAttemptID, created.PaymentAttemptID)
	require.NotEqual(t, old.PaymentSessionID, created.PaymentSessionID)

	replay, err := client.CreateSepReplacementCheckout(ctx, replace)
	require.NoError(t, err)
	require.True(t, replay.ReusedIdempotentResult)
	require.Equal(t, created.PaymentIntentID, replay.PaymentIntentID)
	require.Equal(t, created.PaymentAttemptID, replay.PaymentAttemptID)
	wrong = replace
	wrong.Checkout.IdempotencyKey = uuid.NewString()
	_, err = client.CreateSepReplacementCheckout(ctx, wrong)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryOperationConflict)

	consumed, err := client.AdmitSepRetry(ctx, admit)
	require.NoError(t, err)
	require.Equal(t, model.SepRetryConsumed, consumed.Status)
	require.Equal(t, created.PaymentIntentID, *consumed.ReplacementPaymentIntentID)
	require.Equal(t, created.PaymentAttemptID, *consumed.ReplacementPaymentAttemptID)
	status, err := client.GetPaymentStatus(ctx, extcheckoutpayment.GetPaymentStatusInput{
		SourceType: command.SourceType, SourceID: command.SourceID, SourceVersion: command.SourceVersion,
		PaymentIntentID: old.PaymentIntentID, PaymentAttemptID: &old.PaymentAttemptID,
	})
	require.NoError(t, err)
	require.Equal(t, old.PaymentIntentID, status.PaymentIntentID)
	require.Equal(t, old.PaymentAttemptID, *status.PaymentAttemptID)
	require.NotNil(t, status.RetryAllowed)
	require.False(t, *status.RetryAllowed)
	require.Equal(t, model.SepRetryConsumed, status.SepRetryAdmission.Status)
	require.NotEqual(t, extcheckoutpayment.SucceededPaymentStatus, status.Status)
}

func TestFakeSEPUnknownWindowRequiresExplicitPolicyAndPositiveFence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: "pending"}, &clk)
	require.NoError(t, err)
	_, command := checkoutCommands(t, client, clk.Now())
	command.ProviderCode = "sep"
	command.ProviderCodeFrozen = true
	old, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)
	started := clk.Now()
	admit := sepAdmissionInput(command, old, model.SepRetryUnresolvedAfterWindow)
	evidence := financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &started, RiskPolicyEnabled: true}
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, evidence))

	clk.Time = started.Add(30*time.Minute - time.Second)
	_, err = client.AdmitSepRetry(ctx, admit)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryNotEligible)

	clk.Time = started.Add(30 * time.Minute)
	evidence.RiskPolicyEnabled = false
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, evidence))
	_, err = client.AdmitSepRetry(ctx, admit)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryRiskPolicyDisabled)

	evidence.RiskPolicyEnabled = true
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, evidence))
	grant, err := client.AdmitSepRetry(ctx, admit)
	require.NoError(t, err)
	require.Equal(t, model.SepRetryRecordedUnconsumed, grant.Status)

	next := command
	next.IdempotencyKey = uuid.NewString()
	replace := extcheckoutpayment.CreateSepReplacementCheckoutInput{
		Checkout: next, PreviousPaymentIntentID: old.PaymentIntentID, AdmissionID: grant.ID, Mode: admit.Consent.Mode,
	}
	evidence.RiskPolicyEnabled = false
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, evidence))
	_, err = client.CreateSepReplacementCheckout(ctx, replace)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryRiskPolicyDisabled)

	evidence.RiskPolicyEnabled = true
	evidence.PositiveRecorded = true
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, evidence))
	_, err = client.CreateSepReplacementCheckout(ctx, replace)
	requireSepFailure(t, err, extcheckoutpayment.SepRetryNotEligible)

	retained, err := client.AdmitSepRetry(ctx, admit)
	require.NoError(t, err)
	require.Equal(t, grant.ID, retained.ID)
	require.Equal(t, model.SepRetryRecordedUnconsumed, retained.Status)
	require.Nil(t, retained.ReplacementPaymentIntentID)
	status, err := client.GetPaymentStatus(ctx, extcheckoutpayment.GetPaymentStatusInput{
		SourceType: command.SourceType, SourceID: command.SourceID, SourceVersion: command.SourceVersion,
		PaymentIntentID: old.PaymentIntentID, PaymentAttemptID: &old.PaymentAttemptID,
	})
	require.NoError(t, err)
	require.Equal(t, extcheckoutpayment.ProcessingPaymentStatus, status.Status)
	require.Equal(t, extcheckoutpayment.SucceededRecordedAttemptFinality, *status.AttemptFinality)
	require.Nil(t, status.ReceiptFirstAccounting, "positive provider evidence is not an accounting receipt")
}

func TestFakeSEPBothLostAcknowledgmentsReplaySameHandles(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(sampleFixture)
	require.NoError(t, err)
	contents := string(data)
	for _, method := range []string{"AdmitSepRetry", "CreateSepReplacementCheckout"} {
		before := method + ":\n        otherwise:\n          simulate:\n            outcome: state"
		after := method + ":\n        otherwise:\n          simulate:\n            outcome: lost_response"
		require.Contains(t, contents, before)
		contents = strings.Replace(contents, before, after, 1)
	}

	path := filepath.Join(t.TempDir(), "sep-lost-ack.yaml")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0600))
	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, &clk, path, "sep")
	require.NoError(t, err)
	_, command := checkoutCommands(t, client, clk.Now())
	command.ProviderCode = "sep"
	command.ProviderCodeFrozen = true
	old, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))

	admit := sepAdmissionInput(command, old, model.SepRetryNeverDispatched)
	_, err = client.AdmitSepRetry(ctx, admit)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	grant, err := client.AdmitSepRetry(ctx, admit)
	require.NoError(t, err)
	require.Equal(t, model.SepRetryRecordedUnconsumed, grant.Status)

	command.IdempotencyKey = uuid.NewString()
	replace := extcheckoutpayment.CreateSepReplacementCheckoutInput{
		Checkout: command, PreviousPaymentIntentID: old.PaymentIntentID, AdmissionID: grant.ID, Mode: admit.Consent.Mode,
	}
	_, err = client.CreateSepReplacementCheckout(ctx, replace)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Late positive evidence cannot cause a second charge or invalidate an
	// already committed historical receipt's exact recovery.
	require.NoError(t, client.SetCheckoutSEPVerifyEvidence(old.PaymentIntentID, old.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{
		NeverDispatched: true, PositiveRecorded: true,
	}))
	recovered, err := client.CreateSepReplacementCheckout(ctx, replace)
	require.NoError(t, err)
	require.True(t, recovered.ReusedIdempotentResult)
	consumed, err := client.AdmitSepRetry(ctx, admit)
	require.NoError(t, err)
	require.Equal(t, model.SepRetryConsumed, consumed.Status)
	require.Equal(t, recovered.PaymentIntentID, *consumed.ReplacementPaymentIntentID)
	require.Equal(t, recovered.PaymentAttemptID, *consumed.ReplacementPaymentAttemptID)
	third, err := client.CreateSepReplacementCheckout(ctx, replace)
	require.NoError(t, err)
	require.Equal(t, recovered, third)
}
