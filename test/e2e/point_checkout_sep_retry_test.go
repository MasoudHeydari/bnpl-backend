//go:build development && e2e

package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
)

// This test uses the real HTTP handlers, auth, legal gates, PostgreSQL
// command journal and payment-attempt repositories. Only external services
// are Development providers; no fake database success is injected.
func TestE2E_PointSEPAdmissionReplacement(t *testing.T) {
	runPointSEPAdmissionReplacement(t, 0)
}

// The initial payment window stays at the ordinary ten minutes. Only the
// separate commercial decision TTL differs in the two explicit policies.
func TestE2E_PointSEPAdmissionAfterBankExpiry(t *testing.T) {
	runPointSEPAdmissionReplacement(t, 45)
}

func TestE2E_PointSEPAdmissionRejectsExpiredContract(t *testing.T) {
	runPointSEPAdmissionReplacement(t, 30)
}

func runPointSEPAdmissionReplacement(t *testing.T, decisionMinutes int) {
	t.Helper()
	clk := adapterclock.NewFixed(time.Now().UTC(), time.UTC)
	fx := activatePublishedPointLinkFixtureWithClock(t, 0, &clk, func(cfg *config.Config) {
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep"
	}, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCreditWithPolicy(ctx, t, fx.app, fx.db, fx.profile, decisionMinutes == 0 || decisionMinutes == 30)
	if decisionMinutes != 0 {
		require.NoError(t, fx.fc.SetFixtureCheckoutSessionTTL(10*time.Minute))
		if decisionMinutes != 30 {
			policy := strings.Replace(fakeProviderCheckoutPolicyJSON, `"decision_ttl_seconds":1800`, fmt.Sprintf(`"decision_ttl_seconds":%d`, decisionMinutes*60), 1)
			makeFakeProviderPolicy(t, fx.app, localFakeProviderActor(), localFakeProviderActor(), configuredcheckout.FamilyCode, "merchant_profile", fx.profile.String(), policy)
		}
	}
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	auth[header.IdempotencyKey] = uuid.NewString()
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth,
		status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
	})
	path := base + "checkout-sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK,
		body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration),
	})
	require.NotNil(t, selected.Offer)
	require.Equal(t, "approved", string(selected.Offer.Outcome))
	firstKey := uuid.NewString()
	body := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)
	auth[header.IdempotencyKey] = firstKey
	initial := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: body,
	})
	require.True(t, initial.PaymentRequired)
	require.NotEmpty(t, initial.RedirectURL)
	var contract model.ContractID
	var predecessor model.PaymentAttemptID
	var intent, attempt, obligation string
	var amount uint64
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT c.id, p.id, p.financial_payment_intent_id, p.financial_payment_attempt_id,
       p.financial_collection_obligation_id, p.amount_minor
FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id
JOIN bnpl.payment_attempts p ON p.contract_id=c.id WHERE s.public_token=$1`, created.Token).Scan(&contract, &predecessor, &intent, &attempt, &obligation, &amount))
	mode := model.SepRetryNeverDispatched
	if decisionMinutes == 0 {
		require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(intent, attempt, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	} else {
		var contractDeadline, bankDeadline time.Time
		require.NoError(t, fx.db.QueryRow(ctx, "SELECT expires_at,financial_payment_expires_at FROM bnpl.contracts WHERE id=$1", contract).Scan(&contractDeadline, &bankDeadline))
		clk.Time = clk.Now().Add(4 * time.Minute)
		started := clk.Now().UTC()
		require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(intent, attempt, financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &started, RiskPolicyEnabled: true}))
		mode = model.SepRetryUnresolvedAfterWindow
		clk.Time = started.Add(30*time.Minute + time.Second)
		require.True(t, clk.Now().After(bankDeadline))
		if decisionMinutes == 30 {
			require.False(t, clk.Now().Before(contractDeadline))
			auth[header.IdempotencyKey] = uuid.NewString()
			callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: sepCommandJSON(t, readSEPRetryPredecessor(t, ctx, fx.db, contract).commandBody(mode))})
			var attempts, commands int
			require.NoError(t, fx.db.QueryRow(ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1", contract).Scan(&attempts))
			require.Equal(t, 1, attempts)
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.financial_command_executions WHERE operation IN ('checkout.sep_retry.admit','checkout.sep_retry.replace') AND (immutable_input->>'ContractID'=$1 OR immutable_input->>'PredecessorID'=$2)`, contract.String(), predecessor.String()).Scan(&commands))
			require.Zero(t, commands)
			return
		}
		require.True(t, clk.Now().Before(contractDeadline), "original commercial deadline must still be valid")
	}
	view := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: auth, status: http.StatusOK,
	})
	require.NotNil(t, view.SepRetry)
	require.Equal(t, predecessor, view.SepRetry.PreviousAttemptID)
	require.True(t, view.SepRetry.AdmissionRequired)
	require.True(t, view.SepRetry.CustomerConsentRequired)
	require.Len(t, view.SepRetry.Disclosures, 2)
	require.False(t, view.RetryPaymentAvailable, "ordinary retry is not SEP admission")
	retryBody := fmt.Sprintf(`{"expected_evaluation_generation":%d,"sep_retry":{"previous_attempt_id":%q,"mode":%q,"disclosure_version":%q,"retry_confirmed":true}}`, selected.EvaluationGeneration, predecessor.String(), mode, mode.DisclosureVersion())
	retryKey := uuid.NewString()
	auth[header.IdempotencyKey] = retryKey
	replacement := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: retryBody,
	})
	require.True(t, replacement.PaymentRequired)
	require.NotEmpty(t, replacement.RedirectURL)
	require.NotEqual(t, initial.RedirectURL, replacement.RedirectURL)
	var successor model.PaymentAttemptID
	var successorIntent, successorAttempt, successorObligation, predecessorState string
	var successorAmount uint64
	var resolved bool
	var closed, granted uuid.UUID
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT p.id,p.financial_payment_intent_id,p.financial_payment_attempt_id,p.financial_collection_obligation_id,p.amount_minor,
       old.state,old.financial_outcome_resolved,old.closed_by_sep_admission_command_id,p.replacement_sep_admission_command_id
FROM bnpl.payment_attempts p JOIN bnpl.payment_attempts old ON p.retry_of_attempt_id=old.id WHERE p.contract_id=$1`, contract).Scan(&successor, &successorIntent, &successorAttempt, &successorObligation, &successorAmount, &predecessorState, &resolved, &closed, &granted))
	require.NotEqual(t, predecessor, successor)
	require.NotEqual(t, intent, successorIntent)
	require.NotEqual(t, attempt, successorAttempt)
	require.Equal(t, obligation, successorObligation)
	require.Equal(t, amount, successorAmount)
	require.Equal(t, "submitted", predecessorState)
	require.False(t, resolved, "closure is not accounting resolution")
	require.NotEqual(t, uuid.Nil, closed)
	require.Equal(t, closed, granted)
	after := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: auth, status: http.StatusOK,
	})
	require.True(t, after.ReplacementCreated)
	if after.SepRetry != nil {
		require.NotEqual(t, predecessor, after.SepRetry.PreviousAttemptID)
	}
	replay := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: retryBody,
	})
	require.Equal(t, replacement.RedirectURL, replay.RedirectURL)
	var count, receipts int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, contract).Scan(&count))
	require.Equal(t, 2, count)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.financial_command_executions WHERE operation IN ('checkout.sep_retry.admit','checkout.sep_retry.replace') AND status='succeeded' AND (immutable_input->>'ContractID'=$1 OR immutable_input->>'PredecessorID'=$2)`, contract.String(), predecessor.String()).Scan(&receipts))
	require.Equal(t, 2, receipts)
	// A different command cannot reuse this admission or create a fresh payment.
	auth[header.IdempotencyKey] = uuid.NewString()
	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: retryBody,
	})
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, contract).Scan(&count))
	require.Equal(t, 2, count)
}
