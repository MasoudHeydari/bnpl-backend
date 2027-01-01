//go:build e2e && development

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Inject the same deterministic clock into the existing application factories,
// before creating fixtures. Rebuild the real UseCases rather than modifying
// persisted OTP timestamps or simulating a successful database write.
func useFakeProviderTestClock(t *testing.T, app *bootstrap.App, clk *adapterclock.Fixed) {
	t.Helper()
	require.Equal(t, "test", app.Config.Runtime.Environment)
	require.Equal(t, "fake", app.Config.External.FinancialCore.Provider)
	require.Equal(t, "fake", app.Config.External.Notification.Provider)
	app.Infrastructure.Clock = clk
	external, err := app.NewExternal()
	require.NoError(t, err)
	require.NoError(t, app.External.Close())
	app.External = external
	app.UseCases, err = app.NewUseCases()
	require.NoError(t, err)
}

type sepLinkedCheckoutEvidence struct {
	contract      model.ContractID
	previous      model.PaymentAttemptID
	intent        string
	remoteAttempt string
	obligation    string
	amount        uint64
	generation    int
}

func readSEPRetryPredecessor(t *testing.T, ctx context.Context, db *pgxpool.Pool, contract model.ContractID) sepLinkedCheckoutEvidence {
	t.Helper()
	var row sepLinkedCheckoutEvidence
	require.NoError(t, db.QueryRow(ctx, `
SELECT s.contract_id,p.id,p.financial_payment_intent_id,p.financial_payment_attempt_id,p.financial_collection_obligation_id,p.amount_minor,s.evaluation_generation
FROM bnpl.checkout_sessions s JOIN bnpl.payment_attempts p ON p.contract_id=s.contract_id WHERE s.contract_id=$1`, contract).Scan(&row.contract, &row.previous, &row.intent, &row.remoteAttempt, &row.obligation, &row.amount, &row.generation))
	return row
}

func (r sepLinkedCheckoutEvidence) commandBody(mode model.SepRetryMode) map[string]any {
	return map[string]any{"expected_evaluation_generation": r.generation, "sep_retry": map[string]any{"previous_attempt_id": r.previous.String(), "mode": mode, "disclosure_version": mode.DisclosureVersion(), "retry_confirmed": true}}
}

func sepCommandJSON(t *testing.T, body map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return string(raw)
}

func requireSEPLinkedReplacement(t *testing.T, ctx context.Context, db *pgxpool.Pool, prev sepLinkedCheckoutEvidence) {
	t.Helper()
	var total int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, prev.contract).Scan(&total))
	require.Equal(t, 2, total)
	var intent, attempt, obligation, state string
	var amount uint64
	var resolved bool
	var closed, grant uuid.UUID
	require.NoError(t, db.QueryRow(ctx, `
SELECT p.financial_payment_intent_id,p.financial_payment_attempt_id,p.financial_collection_obligation_id,p.amount_minor,
       old.state,old.financial_outcome_resolved,old.closed_by_sep_admission_command_id,p.replacement_sep_admission_command_id
FROM bnpl.payment_attempts p JOIN bnpl.payment_attempts old ON p.retry_of_attempt_id=old.id WHERE p.contract_id=$1 AND old.id=$2`, prev.contract, prev.previous).Scan(&intent, &attempt, &obligation, &amount, &state, &resolved, &closed, &grant))
	require.NotEqual(t, prev.intent, intent)
	require.NotEqual(t, prev.remoteAttempt, attempt)
	require.Equal(t, prev.obligation, obligation)
	require.Equal(t, prev.amount, amount)
	require.Equal(t, "submitted", state)
	require.False(t, resolved)
	require.NotEqual(t, uuid.Nil, closed)
	require.Equal(t, closed, grant)
}

func TestE2E_OutletSEPAdmissionReplacement(t *testing.T) {
	fx := confirmOnboardedFakeProviderCheckout(t, func(cfg *config.Config) { cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep" })
	prev := readSEPRetryPredecessor(t, fx.ctx, fx.db, fx.contractID)
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	body := sepCommandJSON(t, prev.commandBody(model.SepRetryNeverDispatched))
	fx.auth[header.IdempotencyKey] = uuid.NewString()
	out := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: fx.path + "/confirm", auth: fx.auth, status: http.StatusOK, body: body})
	require.True(t, out.PaymentRequired)
	require.NotEmpty(t, out.RedirectURL)
	requireSEPLinkedReplacement(t, fx.ctx, fx.db, prev)
	replayed := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: fx.path + "/confirm", auth: fx.auth, status: http.StatusOK, body: body})
	require.Equal(t, out.RedirectURL, replayed.RedirectURL)
	// The same key is not an ordinary retry without the explicit disclosure.
	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: fx.path + "/confirm", auth: fx.auth, status: http.StatusConflict, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, prev.generation)})
	fx.auth[header.IdempotencyKey] = uuid.NewString()
	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: fx.path + "/confirm", auth: fx.auth, status: http.StatusConflict, body: body})
	requireSEPLinkedReplacement(t, fx.ctx, fx.db, prev)
}

func TestE2E_HostedSEPAdmissionRequiresCommandBoundOTP(t *testing.T) {
	runHostedSEPAdmissionRequiresCommandBoundOTP(t, false)
}

func TestE2E_HostedSEPAdmissionAfterOldSessionExpiry(t *testing.T) {
	runHostedSEPAdmissionRequiresCommandBoundOTP(t, true)
}

func runHostedSEPAdmissionRequiresCommandBoundOTP(t *testing.T, afterOldExpiry bool) {
	t.Helper()
	clk := adapterclock.NewFixed(time.Now().UTC(), time.UTC)
	merchant := prepareFakePartnerMerchantWithClock(t, &clk, func(cfg *config.Config) { cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep" })
	approveFakePartnerCommercialTerms(t, merchant)
	fc, ok := merchant.app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	if afterOldExpiry {
		require.NoError(t, fc.SetFixtureCheckoutSessionTTL(2*time.Minute))
	}
	hosted := startFakePartnerCheckout(t, merchant, "synthetic-hosted-sep-retry")
	selected := selectFakePartnerCredit(t, merchant.engine, hosted)
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	initial := confirmFakePartnerHostedOTP(t, merchant, hosted, selected.Generation)
	require.True(t, initial.PaymentRequired)
	var contract model.ContractID
	require.NoError(t, merchant.db.QueryRow(merchant.ctx, `SELECT contract_id FROM bnpl.checkout_sessions WHERE public_token=$1`, hosted.token).Scan(&contract))
	prev := readSEPRetryPredecessor(t, merchant.ctx, merchant.db, contract)
	require.NoError(t, fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	if afterOldExpiry {
		var contractDeadline, oldSessionDeadline time.Time
		require.NoError(t, merchant.db.QueryRow(merchant.ctx, "SELECT expires_at,financial_payment_expires_at FROM bnpl.contracts WHERE id=$1", contract).Scan(&contractDeadline, &oldSessionDeadline))
		clk.Time = oldSessionDeadline.Add(time.Second)
		require.True(t, clk.Now().Before(contractDeadline), "old bank session expired while original contract remains valid")
	}
	poll := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodGet, path: hosted.path + "/confirmation-status", status: http.StatusOK})
	var observed checkoutsessionrs.HostedConfirmationStatusSuccessSchema
	require.NoError(t, json.Unmarshal(poll.Body.Bytes(), &observed))
	require.NotNil(t, observed.Data.SepRetry)
	require.Equal(t, prev.previous, observed.Data.SepRetry.PreviousAttemptID)
	require.True(t, observed.Data.SepRetry.AdmissionRequired)
	require.True(t, observed.Data.SepRetry.CustomerConsentRequired)
	require.False(t, observed.Data.RetryPaymentAvailable)
	require.NotContains(t, poll.Body.String(), prev.intent)
	require.NotContains(t, poll.Body.String(), prev.remoteAttempt)
	notification, ok := merchant.app.External.NotificationSubmitter.(*notificationfake.Client)
	require.True(t, ok)
	// Move the exact test clock beyond the persisted OTP reissue window.
	var next time.Time
	require.NoError(t, merchant.db.QueryRow(merchant.ctx, `SELECT ch.next_issue_at FROM bnpl.otp_challenges ch JOIN bnpl.checkout_sessions s ON ch.subject_key=s.id::text WHERE s.public_token=$1`, hosted.token).Scan(&next))
	if reissueAt := next.UTC().Add(time.Second); clk.Now().Before(reissueAt) {
		clk.Time = reissueAt
	}
	key := uuid.NewString()
	headers := map[string]string{header.IdempotencyKey: key}
	body := prev.commandBody(model.SepRetryNeverDispatched)
	issued := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodPost, path: hosted.path + "/otp-challenges", headers: headers, status: http.StatusOK, body: sepCommandJSON(t, body)})
	var sent checkoutsessionrs.HostedExternalOTPSuccessSchema
	require.NoError(t, json.Unmarshal(issued.Body.Bytes(), &sent))
	require.True(t, sent.Data.OTPSent)
	code, ok := notification.TakeOTP(fakeProviderCustomerMobile, merchant.app.Config.Usecases.CheckoutSession.EffectiveOTPTemplateID())
	require.True(t, ok && len(code) == 6)
	body["otp_code"] = code
	// A correct OTP for another command or mode must not be consumed.
	wrongKey := map[string]string{header.IdempotencyKey: uuid.NewString()}
	callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodPost, path: hosted.path + "/confirm", headers: wrongKey, status: http.StatusConflict, body: sepCommandJSON(t, body)})
	wrongMode := prev.commandBody(model.SepRetryUnresolvedAfterWindow)
	wrongMode["otp_code"] = code
	callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodPost, path: hosted.path + "/confirm", headers: headers, status: http.StatusConflict, body: sepCommandJSON(t, wrongMode)})
	var usable bool
	require.NoError(t, merchant.db.QueryRow(merchant.ctx, `SELECT ch.verified_at IS NULL AND ch.attempt_count=0 AND ch.verifier IS NOT NULL FROM bnpl.otp_challenges ch JOIN bnpl.checkout_sessions s ON ch.subject_key=s.id::text WHERE s.public_token=$1`, hosted.token).Scan(&usable))
	require.True(t, usable)
	confirmed := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodPost, path: hosted.path + "/confirm", headers: headers, status: http.StatusOK, body: sepCommandJSON(t, body)})
	var replacement checkoutsessionrs.HostedExternalConfirmSuccessSchema
	require.NoError(t, json.Unmarshal(confirmed.Body.Bytes(), &replacement))
	require.True(t, replacement.Data.PaymentRequired)
	require.NotEmpty(t, replacement.Data.RedirectURL)
	require.NotEqual(t, initial.RedirectURL, replacement.Data.RedirectURL)
	requireSEPLinkedReplacement(t, merchant.ctx, merchant.db, prev)
	afterPoll := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodGet, path: hosted.path + "/confirmation-status", status: http.StatusOK})
	var after checkoutsessionrs.HostedConfirmationStatusSuccessSchema
	require.NoError(t, json.Unmarshal(afterPoll.Body.Bytes(), &after))
	require.True(t, after.Data.ReplacementCreated)
	if after.Data.SepRetry != nil {
		require.NotEqual(t, prev.previous, after.Data.SepRetry.PreviousAttemptID)
	}
	// A consumed OTP is never authentication for a later operation.
	callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{method: http.MethodPost, path: hosted.path + "/confirm", headers: headers, status: http.StatusConflict, body: sepCommandJSON(t, body)})
	requireSEPLinkedReplacement(t, merchant.ctx, merchant.db, prev)
}
