//go:build development && e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// Observe the real Development FC state machine while pausing one RPC at its
// transport boundary. This neither fabricates an FC result nor hands ownership
// of the PostgreSQL command/attempt transaction to the test.
type sepAdmissionBarrierFC struct {
	extcheckoutpayment.Client
	extmerchantsettlement.BusinessSettlementClient
	admissions        atomic.Int32
	replacements      atomic.Int32
	pauseAt           int32
	entered           chan struct{}
	release           chan struct{}
	beforeReplacement func(context.Context, extcheckoutpayment.CreateSepReplacementCheckoutInput) error
}

func (c *sepAdmissionBarrierFC) AdmitSepRetry(ctx context.Context, input extcheckoutpayment.AdmitSepRetryInput) (model.SepRetryAdmission, error) {
	if c.admissions.Add(1) == c.pauseAt {
		close(c.entered)
		select {
		case <-c.release:
		case <-ctx.Done():
			return model.SepRetryAdmission{}, ctx.Err()
		}
	}
	return c.Client.AdmitSepRetry(ctx, input)
}

func (c *sepAdmissionBarrierFC) CreateSepReplacementCheckout(ctx context.Context, input extcheckoutpayment.CreateSepReplacementCheckoutInput) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	c.replacements.Add(1)
	if c.beforeReplacement != nil {
		if err := c.beforeReplacement(ctx, input); err != nil {
			return extcheckoutpayment.CreateCheckoutPaymentResult{}, err
		}
	}
	return c.Client.CreateSepReplacementCheckout(ctx, input)
}

func TestE2E_PointSEPUnknownWindowCompetingCommandsAndLostACK(t *testing.T) {
	runPointSEPUnknownWindowCompetingCommandsAndLostACK(t, false, false)
}

func TestE2E_PointSEPWorkerRecoversOnlyDispatchedCommands(t *testing.T) {
	runPointSEPUnknownWindowCompetingCommandsAndLostACK(t, true, false)
}

func TestE2E_PointSEPWorkerRecoversHistoricalHandlesAfterDeadline(t *testing.T) {
	runPointSEPUnknownWindowCompetingCommandsAndLostACK(t, true, true)
}

func runPointSEPUnknownWindowCompetingCommandsAndLostACK(t *testing.T, worker, afterDeadline bool) {
	t.Helper()
	root, err := repositoryRoot()
	require.NoError(t, err)
	original, err := os.ReadFile(filepath.Join(root, "configs/fakes/financial-core.yaml"))
	require.NoError(t, err)
	fixture := string(original)
	for _, rpc := range []string{"AdmitSepRetry", "CreateSepReplacementCheckout"} {
		before := "      " + rpc + ":\n        otherwise:\n          simulate:\n            outcome: state"
		after := strings.Replace(before, "outcome: state", "outcome: lost_response", 1)
		require.Contains(t, fixture, before)
		fixture = strings.Replace(fixture, before, after, 1)
	}
	fixturePath := filepath.Join(t.TempDir(), "financial-sep-lost.yaml")
	require.NoError(t, os.WriteFile(fixturePath, []byte(fixture), 0600))
	clk := adapterclock.NewFixed(time.Now().UTC(), time.UTC)
	fx := activatePublishedPointLinkFixtureWithClock(t, 0, &clk, func(cfg *config.Config) {
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep"
		cfg.External.FinancialCore.Fake.FixturesFile = fixturePath
	}, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCreditWithPolicy(ctx, t, fx.app, fx.db, fx.profile, false)
	// Use a legitimate one-hour initial payment window via the existing policy
	// commands, not a post-issuance update of frozen Contract economics.
	longPolicy := strings.Replace(fakeProviderCheckoutPolicyJSON, `"initial_payment_window_seconds":600`, `"initial_payment_window_seconds":3600`, 1)
	longPolicy = strings.Replace(longPolicy, `"decision_ttl_seconds":1800`, `"decision_ttl_seconds":3600`, 1)
	makeFakeProviderPolicy(t, fx.app, localFakeProviderActor(), localFakeProviderActor(), configuredcheckout.FamilyCode, "merchant_profile", fx.profile.String(), longPolicy)
	fc := &sepAdmissionBarrierFC{Client: fx.app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc, pauseAt: 4, entered: make(chan struct{}), release: make(chan struct{})}
	fx.app.External.CheckoutPaymentClient = fc
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	engine := newFakeProviderEngine(t, fx.app)
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	auth[header.IdempotencyKey] = uuid.NewString()
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	path := base + "checkout-sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration)})
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	auth[header.IdempotencyKey] = uuid.NewString()
	originalKey := auth[header.IdempotencyKey]
	initial := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)})
	require.True(t, initial.PaymentRequired)
	var contract model.ContractID
	var expires time.Time
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT c.id,c.expires_at FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id WHERE s.public_token=$1`, created.Token).Scan(&contract, &expires))
	require.True(t, expires.After(clk.Now().Add(31*time.Minute)), "the original BNPL business window must still be valid")
	prev := readSEPRetryPredecessor(t, ctx, fx.db, contract)
	started := clk.Now().UTC()
	evidence := financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &started, RiskPolicyEnabled: false}
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
	neverBody := sepCommandJSON(t, prev.commandBody(model.SepRetryNeverDispatched))
	unknownBody := sepCommandJSON(t, prev.commandBody(model.SepRetryUnresolvedAfterWindow))
	confirm := func(key, body string, status int) paymentLinkAcceptanceData {
		return callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: withHeader(auth, header.IdempotencyKey, key), status: status, body: body})
	}
	// FC alone can distinguish Verify started from never dispatched and can
	// reject before the agreed window or when its risk policy is disabled.
	confirm(uuid.NewString(), neverBody, http.StatusConflict)
	clk.Time = started.Add(30*time.Minute - time.Second)
	confirm(uuid.NewString(), unknownBody, http.StatusConflict)
	clk.Time = started.Add(30 * time.Minute)
	confirm(uuid.NewString(), unknownBody, http.StatusConflict)
	require.EqualValues(t, 3, fc.admissions.Load())
	require.Zero(t, fc.replacements.Load())
	var attempts int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, contract).Scan(&attempts))
	require.Equal(t, 1, attempts)
	evidence.RiskPolicyEnabled = true
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
	key := uuid.NewString()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, path+"/confirm", strings.NewReader(unknownBody))
	request.Header.Set("Content-Type", "application/json")
	for name, value := range withHeader(auth, header.IdempotencyKey, key) {
		request.Header.Set(name, value)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { recorder := httptest.NewRecorder(); engine.ServeHTTP(recorder, request); done <- recorder }()
	released := false
	defer func() {
		if !released {
			close(fc.release)
			<-done
		}
	}()
	select {
	case <-fc.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("admission transport barrier not reached")
	}
	// Different tabs cannot send two FC admissions even during an unanswered RPC.
	confirm(uuid.NewString(), unknownBody, http.StatusConflict)
	require.EqualValues(t, 4, fc.admissions.Load())
	// An ordinary replay cannot expose the predecessor URL after an admission
	// dispatch has become uncertain, even before FC's grant is received.
	confirm(originalKey, fmt.Sprintf(`{"expected_evaluation_generation":%d}`, prev.generation), http.StatusServiceUnavailable)
	close(fc.release)
	released = true
	select {
	case first := <-done:
		require.Equal(t, http.StatusServiceUnavailable, first.Code, first.Body.String())
	case <-time.After(20 * time.Second):
		t.Fatal("admission response not returned")
	}
	// Admission committed on FC, but its response was lost. Another key is
	// still forbidden; exactly the original command can recover the grant.
	confirm(uuid.NewString(), unknownBody, http.StatusConflict)
	require.EqualValues(t, 4, fc.admissions.Load())
	if worker {
		// A scheduled run may recover the already dispatched admission.
		// It must not consume the grant or authorize an additional payment.
		require.NoError(t, fx.app.UseCases.PaymentAttemptReconciliation.ProcessDue(ctx))
		require.EqualValues(t, 5, fc.admissions.Load())
		require.Zero(t, fc.replacements.Load())
		var closed bool
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT closed_by_sep_admission_command_id IS NOT NULL FROM bnpl.payment_attempts WHERE id=$1`, prev.previous).Scan(&closed))
		require.True(t, closed)
		require.NoError(t, fx.app.UseCases.PaymentAttemptReconciliation.ProcessDue(ctx))
		require.Zero(t, fc.replacements.Load())
		require.EqualValues(t, 5, fc.admissions.Load())
	}
	confirm(key, unknownBody, http.StatusServiceUnavailable)
	require.EqualValues(t, 5, fc.admissions.Load())
	require.EqualValues(t, 1, fc.replacements.Load())
	var reserved int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1 AND replacement_sep_admission_command_id IS NOT NULL AND financial_payment_intent_id IS NULL`, contract).Scan(&reserved))
	require.Equal(t, 1, reserved)
	// The replacement itself also committed on FC with a lost ACK. Exact
	// replay recovers the same technical successor and immutable money.
	if worker {
		if afterDeadline {
			clk.Time = expires.Add(time.Second)
			// Recovery retains handles but cannot recreate or expose an
			// expired customer action. Invoke the command-recovery part of
			// the same worker to isolate it from subsequent status polls.
			require.NoError(t, fx.app.UseCases.FinancialCorePaymentResult.RecoverCheckoutSepCommands(ctx, 10))
			require.EqualValues(t, 2, fc.replacements.Load())
			var successor model.PaymentAttemptID
			var handle, providerAttempt, session *string
			var resolved bool
			var state string
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT id,financial_payment_intent_id,financial_payment_attempt_id,financial_payment_session_id,financial_outcome_resolved,state FROM bnpl.payment_attempts WHERE retry_of_attempt_id=$1`, prev.previous).Scan(&successor, &handle, &providerAttempt, &session, &resolved, &state))
			require.NotNil(t, handle)
			require.NotNil(t, providerAttempt)
			require.NotNil(t, session)
			require.Equal(t, "reconciliation_required", state)
			require.False(t, resolved)
			require.NoError(t, fx.app.UseCases.FinancialCorePaymentResult.RecoverCheckoutSepCommands(ctx, 10))
			require.EqualValues(t, 2, fc.replacements.Load())

			// An authoritative receipt reported after the frozen purchase
			// deadline is still retained on A. The existing business deadline
			// and exposure guard remain intact: no fabricated timely bank
			// payment, contract activation or merchant recognition.
			evidence.PositiveRecorded = true
			require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
			accounting, err := fx.fc.RecordCheckoutSEPAccounting(prev.intent, prev.remoteAttempt)
			require.NoError(t, err)
			out, err := fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx,
				financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: successor, Generation: 2})
			require.NoError(t, err)
			require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
			var proofID *uuid.UUID
			var appliedAt *time.Time
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT financial_accounting_receipt_id,applied_at FROM bnpl.payment_attempts WHERE id=$1`, prev.previous).Scan(&proofID, &appliedAt))
			require.NotNil(t, proofID)
			require.Equal(t, accounting.ReceiptID, proofID.String())
			require.Nil(t, appliedAt)
			var contractStatus model.ContractStatus
			var entitlement *string
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT status,financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1`, contract).Scan(&contractStatus, &entitlement))
			require.Equal(t, model.PaymentPendingContractStatus, contractStatus)
			require.Nil(t, entitlement)
			callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/cancel", auth: auth, status: http.StatusConflict, body: `{}`})
			clk.Time = expires.Add(24 * time.Hour)
			_, err = fx.app.UseCases.Contract.ExpireDuePaymentPendingContracts(ctx)
			require.NoError(t, err)
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.contracts WHERE id=$1`, contract).Scan(&contractStatus))
			require.Equal(t, model.PaymentPendingContractStatus, contractStatus, "positive receipt must prevent local exposure release")
			return
		}
		require.NoError(t, fx.app.UseCases.PaymentAttemptReconciliation.ProcessDue(ctx))
		require.EqualValues(t, 2, fc.replacements.Load())
		require.NoError(t, fx.app.UseCases.PaymentAttemptReconciliation.ProcessDue(ctx))
		require.EqualValues(t, 2, fc.replacements.Load())
	}
	replacement := confirm(key, unknownBody, http.StatusOK)
	require.True(t, replacement.PaymentRequired)
	require.NotEqual(t, initial.RedirectURL, replacement.RedirectURL)
	require.EqualValues(t, 2, fc.replacements.Load())
	requireSEPLinkedReplacement(t, ctx, fx.db, prev)
	replayed := confirm(key, unknownBody, http.StatusOK)
	require.Equal(t, replacement.RedirectURL, replayed.RedirectURL)
	require.EqualValues(t, 2, fc.replacements.Load())
	var admitted, refused, replaced int
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE operation='checkout.sep_retry.admit' AND status='succeeded' AND generation=2),
count(*) FILTER (WHERE operation='checkout.sep_retry.admit' AND evidence ? 'sep_dispatch_rejection_1' AND result IS NULL),
count(*) FILTER (WHERE operation='checkout.sep_retry.replace' AND status='succeeded' AND generation=2)
FROM bnpl.financial_command_executions WHERE immutable_input->>'PredecessorID'=$1`, prev.previous.String()).Scan(&admitted, &refused, &replaced))
	require.Equal(t, 1, admitted)
	require.Equal(t, 3, refused)
	require.Equal(t, 1, replaced)
}

func TestE2E_PointSEPConsumptionRefusalRetainsUnresolvedHistory(t *testing.T) {
	fx := activatePublishedPointLinkFixtureConfigured(t, 0, func(cfg *config.Config) { cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep" }, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCredit(ctx, t, fx.app, fx.db, fx.profile)
	fc := &sepAdmissionBarrierFC{Client: fx.app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc}
	fx.app.External.CheckoutPaymentClient = fc
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	engine := newFakeProviderEngine(t, fx.app)
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	auth[header.IdempotencyKey] = uuid.NewString()
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	path := base + "checkout-sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration)})
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	auth[header.IdempotencyKey] = uuid.NewString()
	initial := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)})
	require.True(t, initial.PaymentRequired)
	var contract model.ContractID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT contract_id FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&contract))
	prev := readSEPRetryPredecessor(t, ctx, fx.db, contract)
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	// The real FC simulator observes a positive receipt after granting admission
	// but before consuming it. No local success/financial result is injected.
	fc.beforeReplacement = func(_ context.Context, _ extcheckoutpayment.CreateSepReplacementCheckoutInput) error {
		return fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, financialcorefake.SEPVerifyEvidence{NeverDispatched: true, PositiveRecorded: true})
	}
	body := sepCommandJSON(t, prev.commandBody(model.SepRetryNeverDispatched))
	auth[header.IdempotencyKey] = uuid.NewString()
	for i := 0; i < 2; i++ {
		callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: body})
	}
	require.EqualValues(t, 1, fc.admissions.Load())
	require.EqualValues(t, 1, fc.replacements.Load(), "definitively refused consumption does not send again")
	var oldUnresolved, successorUnresolved, contractPending bool
	var attemptCount, remoteSuccessorCount, refusalCount int
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT NOT old.financial_outcome_resolved AND old.state='submitted' AND old.closed_by_sep_admission_command_id IS NOT NULL,
       NOT successor.financial_outcome_resolved AND successor.state='created' AND successor.financial_payment_intent_id IS NULL,
       c.status='payment_pending' AND c.financial_merchant_entitlement_id IS NULL,
       (SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id),
       (SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id AND p.id<>old.id AND p.financial_payment_intent_id IS NOT NULL),
       (SELECT count(*) FROM bnpl.financial_command_executions e WHERE e.operation='checkout.sep_retry.replace' AND e.immutable_input->>'PredecessorID'=old.id::text AND e.result IS NULL AND e.evidence ? 'sep_dispatch_rejection_1')
FROM bnpl.contracts c JOIN bnpl.payment_attempts old ON old.contract_id=c.id JOIN bnpl.payment_attempts successor ON successor.retry_of_attempt_id=old.id WHERE c.id=$1`, contract).Scan(&oldUnresolved, &successorUnresolved, &contractPending, &attemptCount, &remoteSuccessorCount, &refusalCount))
	require.True(t, oldUnresolved)
	require.True(t, successorUnresolved)
	require.True(t, contractPending)
	require.Equal(t, 2, attemptCount)
	require.Zero(t, remoteSuccessorCount)
	require.Equal(t, 1, refusalCount)
	auth[header.IdempotencyKey] = uuid.NewString()
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: body})
	require.EqualValues(t, 1, fc.admissions.Load())
	require.EqualValues(t, 1, fc.replacements.Load())
}
