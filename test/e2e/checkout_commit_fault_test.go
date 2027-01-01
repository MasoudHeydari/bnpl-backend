//go:build e2e

package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var errCheckoutCommitLost = errors.New("test: committed transaction acknowledgement lost")

// Decorate the existing concrete Pool's result, not a fake transaction. The
// callback commits using Postgres.Conn.Tx, then an independent connection
// observes the committed target row before an artificial transport error is
// returned to its caller. This models application-visible ACK loss, not an
// actual network packet loss. No production fault injection hook is required.
type checkoutCommitFaultPool struct {
	repo.Pool
	observe func() bool
	lost    int
	trace   *checkoutCommitTrace
}

func (p *checkoutCommitFaultPool) Conn(ctx context.Context, f repo.ConnHandler) error {
	err := p.Pool.Conn(ctx, f)
	if err != nil {
		return err
	}

	if p.observe != nil && p.observe() {
		p.observe = nil
		p.lost++
		return errCheckoutCommitLost
	}

	return nil
}

// pgx QueryTracer records errors at the actual SQL protocol boundary before
// the adapter maps a constraint error to an application error. It establishes
// whether PostgreSQL rejected an ordinary write or COMMIT itself.
type checkoutCommitTrace struct {
	mu       sync.Mutex
	failures []string
}
type checkoutCommitTraceKey struct{}

func (tr *checkoutCommitTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, checkoutCommitTraceKey{}, data.SQL)
}
func (tr *checkoutCommitTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err == nil || !strings.Contains(data.Err.Error(), "TEST_CHECKOUT_COMMIT_FAULT") {
		return
	}
	sql, _ := ctx.Value(checkoutCommitTraceKey{}).(string)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.failures = append(tr.failures, strings.ToLower(strings.TrimSpace(sql)))
}
func (tr *checkoutCommitTrace) observed() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]string(nil), tr.failures...)
}
func newCommitFaultPool(t *testing.T, db *pgxpool.Pool, tr *checkoutCommitTrace) *postgres.Pool {
	t.Helper()
	cfg := db.Config().Copy()
	cfg.ConnConfig.Tracer = tr
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return &postgres.Pool{Pool: pool}
}

func independentCommitObserver(t *testing.T, db *pgxpool.Pool) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(t.Context(), db.Config().ConnConfig.Copy())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// A real PostgreSQL AFTER trigger fails after the row has been inserted. Its
// deferred constraint variant runs as part of COMMIT, after all ordinary SQL
// writes successfully finished. Both faults are restricted to this disposable
// database and removed before any recovery attempt.
func installCheckoutCommitFault(t *testing.T, db *pgxpool.Pool, mode string) func() {
	t.Helper()
	ctx := t.Context()
	table := "payment_attempt_items"
	event := "INSERT"
	condition := ""
	trigger := "CREATE TRIGGER"
	deferClause := ""
	if mode == "commit_rejected" || mode == "result_rollback" {
		trigger = "CREATE CONSTRAINT TRIGGER"
		deferClause = "DEFERRABLE INITIALLY DEFERRED"
	}

	if mode == "result_rollback" {
		table = "payment_attempts"
		event = "UPDATE"
		condition = "WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.state = 'submitted' AND NEW.retry_of_attempt_id IS NOT NULL)"
	}

	code := "23514"
	if mode == "initial_before_commit" {
		code = "40001"
	}
	_, err := db.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION bnpl.test_checkout_commit_fault() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'TEST_CHECKOUT_COMMIT_FAULT' USING ERRCODE = '%s';
END; $$`, code))
	require.NoError(t, err)
	_, err = db.Exec(ctx, fmt.Sprintf(`%s test_checkout_commit_fault AFTER %s ON bnpl.%s %s FOR EACH ROW %s EXECUTE FUNCTION bnpl.test_checkout_commit_fault()`, trigger, event, table, deferClause, condition))
	require.NoError(t, err)
	var removed bool
	remove := func() {
		if removed {
			return
		}
		removed = true
		_, err := db.Exec(context.Background(), `DROP TRIGGER test_checkout_commit_fault ON bnpl.`+table+`; DROP FUNCTION bnpl.test_checkout_commit_fault()`)
		require.NoError(t, err)
	}
	t.Cleanup(remove)
	return remove
}

type checkoutCommitSnapshot struct {
	SessionStatus, ContractStatus                       string
	ContractID                                          model.ContractID
	Attempts, Items, Claims, ContractCount, OutboxCount int
	Exposure                                            int64
	Entitlement                                         bool
	AttemptID                                           model.PaymentAttemptID
	Predecessor                                         *model.PaymentAttemptID
	Key, Fingerprint, State                             string
	Intent, Session                                     *string
	ContractIntent, ContractSession                     *string
	ActiveClaimID                                       string
}

func checkoutCommitState(t *testing.T, conn *pgx.Conn, session model.CheckoutSessionID) checkoutCommitSnapshot {
	t.Helper()
	var s checkoutCommitSnapshot
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT s.status,c.status,c.id,
 (SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=c.id),
 (SELECT count(*) FROM bnpl.payment_attempt_items pi JOIN bnpl.payment_attempts pa ON pa.id=pi.payment_attempt_id WHERE pa.contract_id=c.id),
 (SELECT count(*) FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=s.id AND released_at IS NULL),
 (SELECT count(*) FROM bnpl.contracts WHERE decision_id=c.decision_id),
 (SELECT count(*) FROM bnpl.integration_outbox),
 a.exposure_amount_minor,c.financial_merchant_entitlement_id IS NOT NULL,
 p.id,p.retry_of_attempt_id,p.idempotency_key,p.request_fingerprint,p.state,p.financial_payment_intent_id,p.financial_payment_session_id,
 c.financial_payment_intent_id,c.financial_payment_session_id,
 (SELECT id::text FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=s.id AND released_at IS NULL)
 FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id
 JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id
 JOIN LATERAL (SELECT pa.* FROM bnpl.payment_attempts pa WHERE pa.contract_id=c.id AND NOT EXISTS (SELECT 1 FROM bnpl.payment_attempts successor WHERE successor.retry_of_attempt_id=pa.id) ORDER BY pa.created_at DESC, pa.id DESC LIMIT 1) p ON true
 WHERE s.id=$1`, session).Scan(&s.SessionStatus, &s.ContractStatus, &s.ContractID, &s.Attempts, &s.Items, &s.Claims, &s.ContractCount, &s.OutboxCount, &s.Exposure, &s.Entitlement, &s.AttemptID, &s.Predecessor, &s.Key, &s.Fingerprint, &s.State, &s.Intent, &s.Session, &s.ContractIntent, &s.ContractSession, &s.ActiveClaimID))
	return s
}

type checkoutCommitFCRecord struct {
	Input  checkoutpayment.CreateCheckoutPaymentInput
	Result checkoutpayment.CreateCheckoutPaymentResult
}

// Preserve all official fake capabilities, including Point settlement position
// and readiness. Capture RPC calls separately from unique committed sessions.
type checkoutCommitRecordingFC struct {
	*financialcorefake.Client
	readiness    checkoutpayment.Client
	calls        []checkoutCommitFCRecord
	entitlements int
	prepares     int
}

func (c *checkoutCommitRecordingFC) ReadSettlementDestination(ctx context.Context, merchant model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	return c.readiness.ReadSettlementDestination(ctx, merchant)
}

func (c *checkoutCommitRecordingFC) CreateCheckoutPayment(ctx context.Context, in checkoutpayment.CreateCheckoutPaymentInput) (checkoutpayment.CreateCheckoutPaymentResult, error) {
	out, err := c.Client.CreateCheckoutPayment(ctx, in)
	c.calls = append(c.calls, checkoutCommitFCRecord{in, out})
	return out, err
}

func (c *checkoutCommitRecordingFC) PrepareCollectionObligation(ctx context.Context, in checkoutpayment.PrepareCollectionObligationInput) (checkoutpayment.PrepareCollectionObligationResult, error) {
	c.prepares++
	return c.Client.PrepareCollectionObligation(ctx, in)
}

func (c *checkoutCommitRecordingFC) RecordMerchantEntitlement(ctx context.Context, in checkoutpayment.RecordMerchantEntitlementInput) (checkoutpayment.RecordMerchantEntitlementResult, error) {
	c.entitlements++
	return c.Client.RecordMerchantEntitlement(ctx, in)
}

type checkoutCommitFixture struct {
	db          *pgxpool.Pool
	pool        *checkoutCommitFaultPool
	observer    *pgx.Conn
	session     model.CheckoutSessionID
	confirm     func(string) error
	failCurrent func(checkoutCommitSnapshot)
	fresh       func()
	counts      func() (int, int, int) // RPCs, unique sessions, entitlements
	verifyFC    func(checkoutCommitSnapshot)
	writeRPCs   func() int
}

func prepareGenericCommitFaultFixture(t *testing.T) checkoutCommitFixture {
	t.Helper()
	resetDatabase(t)
	ext := newExternalCustomer(t)
	tr := &checkoutCommitTrace{}
	p := &checkoutCommitFaultPool{Pool: newCommitFaultPool(t, testDB, tr), trace: tr}
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: ext, pool: p})
	seed := seedInitialPaymentCheckout(t, h, ext)
	first := confirmInputForSeed(seed)
	first.IdempotencyKey = "initial-commit-fault"
	out, err := h.CheckoutSession.Confirm(h.ctx, first)
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)
	obs := independentCommitObserver(t, testDB)
	fx := checkoutCommitFixture{db: testDB, pool: p, observer: obs, session: seed.Session.ID}
	fx.confirm = func(key string) error {
		in := first
		in.IdempotencyKey = key
		_, err := h.CheckoutSession.Confirm(h.ctx, in)
		return err
	}
	fx.failCurrent = func(s checkoutCommitSnapshot) {
		contract := h.queryContractBySession(h.querySession(seed.Session.ID))
		attempt := h.queryCheckoutPaymentAttempt(s.ContractID)
		require.Equal(t, s.AttemptID, attempt.ID)
		h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(attempt, contract, uuid.NewString()))
		h.clock.Time = h.clock.Time.Add(time.Millisecond)
	}
	fx.fresh = func() {
		p.Pool = newCommitFaultPool(t, testDB, tr)
		// Re-enter through a fresh physical connection pool after any durable
		// session-create lease had a chance to expire, preserving fake FC receipts.
		var lease *time.Time
		require.NoError(t, obs.QueryRow(t.Context(), `SELECT max(financial_session_create_lease_until) FROM bnpl.payment_attempts WHERE contract_id=(SELECT contract_id FROM bnpl.checkout_sessions WHERE id=$1)`, seed.Session.ID).Scan(&lease))
		if lease != nil && !lease.Before(h.clock.Now()) {
			h.clock.Time = lease.Add(time.Second)
		}
	}
	fx.counts = func() (int, int, int) {
		return h.fc.callCount(fcCallCreateCheckoutPayment, ""), h.fc.committedPaymentCount(), h.fc.committedEntitlementCount()
	}
	fx.writeRPCs = func() int {
		return h.fc.callCount(fcCallPrepareCollectionObligation, "") + h.fc.callCount(fcCallCreateCheckoutPayment, "") + h.fc.callCount(fcCallRecordMerchantEntitlement, "")
	}
	fx.verifyFC = func(s checkoutCommitSnapshot) {
		result, ok := h.fc.committedPaymentByKey(s.Key)
		require.True(t, ok)
		require.NotNil(t, s.Intent)
		require.Equal(t, result.PaymentIntentID, *s.Intent)
		require.NotNil(t, s.Session)
		require.Equal(t, result.PaymentSessionID, *s.Session)
	}
	fx.failCurrent(checkoutCommitState(t, obs, fx.session))
	return fx
}

func prepareLinkCommitFaultFixture(t *testing.T, point bool) checkoutCommitFixture {
	t.Helper()
	var app *bootstrap.App
	var db *pgxpool.Pool
	var fc *financialcorefake.Client
	var engine *gin.Engine
	var path string
	var auth map[string]string
	var session model.CheckoutSessionID
	var generation int
	if point {
		fx := activatePublishedPointLinkFixture(t, "pay_in_4_upfront")
		app, db, fc, engine = fx.app, fx.db, fx.fc, fx.engine
		customer := prepareFakeProviderCheckoutCredit(fakeProviderCheckoutContext(t), t, app, db, fx.profile)
		auth = authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
		auth["Idempotency-Key"] = uuid.NewString()
		base := "/api/v1/payment-links/"
		created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
		path = base + "checkout-sessions/" + created.Token
		selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration)})
		auth["Idempotency-Key"] = uuid.NewString()
		out := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)})
		require.True(t, out.PaymentRequired)
		require.NoError(t, db.QueryRow(t.Context(), `SELECT id,evaluation_generation FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&session, &generation))
	} else {
		fx := confirmOnboardedFakeProviderCheckout(t)
		app, db, fc, engine, path, auth = fx.app, fx.db, fx.fc, fx.engine, fx.path, fx.auth
		require.NoError(t, db.QueryRow(t.Context(), `SELECT id,evaluation_generation FROM bnpl.checkout_sessions WHERE contract_id=$1`, fx.contractID).Scan(&session, &generation))
	}

	obs := independentCommitObserver(t, db)
	recorder := &checkoutCommitRecordingFC{Client: fc, readiness: app.External.CheckoutPaymentClient}
	app.External.CheckoutPaymentClient = recorder
	originalPool, ok := app.Pool.(*postgres.Pool)
	require.True(t, ok)
	tr := &checkoutCommitTrace{}
	p := &checkoutCommitFaultPool{Pool: newCommitFaultPool(t, originalPool.Pool, tr), trace: tr}
	originalUseCases, originalClock := app.UseCases, app.Infrastructure.Clock
	t.Cleanup(func() {
		app.Pool = originalPool
		app.UseCases = originalUseCases
		app.Infrastructure.Clock = originalClock
		app.External.CheckoutPaymentClient = recorder.readiness
	})
	app.Pool = p
	clk := adapterclock.NewFixed(app.Infrastructure.Clock.Now(), time.UTC)
	app.Infrastructure.Clock = &clk
	fresh := func() {
		var lease *time.Time
		require.NoError(t, obs.QueryRow(t.Context(), `SELECT max(financial_session_create_lease_until) FROM bnpl.payment_attempts WHERE contract_id=(SELECT contract_id FROM bnpl.checkout_sessions WHERE id=$1)`, session).Scan(&lease))
		if lease != nil && !lease.Before(clk.Now()) {
			clk.Time = lease.Add(time.Second)
		}
		clk.Time = clk.Time.Add(time.Millisecond)
		merchantReference := app.External.MerchantReferenceClient
		if fixture, ok := merchantReference.(pointLinkMerchantReferenceFixture); ok {
			// The original Point fixture overrides only runtime Merchant reads;
			// construct UCs from its full underlying fake provider contract.
			app.External.MerchantReferenceClient = fixture.ReferenceClient
		}
		rebuilt, err := app.NewUseCases()
		app.External.MerchantReferenceClient = merchantReference
		require.NoError(t, err)
		app.UseCases = rebuilt
		engine = newFakeProviderEngine(t, app)
	}
	fresh()
	fx := checkoutCommitFixture{db: db, pool: p, observer: obs, session: session, fresh: fresh}
	fx.confirm = func(key string) error {
		request := httptest.NewRequest(http.MethodPost, path+"/confirm", strings.NewReader(fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation)))
		request.Header.Set("Content-Type", "application/json")
		for name, val := range auth {
			request.Header.Set(name, val)
		}
		request.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			return fmt.Errorf("confirm HTTP %d: %s", response.Code, response.Body.String())
		}
		return nil
	}
	fx.failCurrent = func(s checkoutCommitSnapshot) {
		require.NotNil(t, s.Intent)
		require.NoError(t, fc.SetCheckoutOutcome(*s.Intent, checkoutpayment.FailedPaymentStatus))
		registry, err := app.RegisterConsumers()
		require.NoError(t, err)
		topic := app.Config.PaymentResultsTopic()
		publisher := fakeProviderPaymentPublisher(func(ctx context.Context, _ string, msg messaging.Message) error { return registry.Handle(ctx, msg) })
		require.NoError(t, fc.PublishPaymentResult(fakeProviderCheckoutContext(t), publisher, topic, *s.Intent))
	}
	fx.counts = func() (int, int, int) {
		unique := map[string]bool{}
		for _, call := range recorder.calls {
			if call.Result.PaymentSessionID != "" {
				unique[call.Result.PaymentSessionID] = true
			}
		}
		return len(recorder.calls), 1 + len(unique), recorder.entitlements
	}
	fx.writeRPCs = func() int { return recorder.prepares + len(recorder.calls) + recorder.entitlements }
	fx.verifyFC = func(s checkoutCommitSnapshot) {
		require.NotNil(t, s.Intent)
		require.NotNil(t, s.Session)
		var found []checkoutCommitFCRecord
		for _, call := range recorder.calls {
			if call.Input.IdempotencyKey == s.Key {
				found = append(found, call)
			}
		}
		require.NotEmpty(t, found)
		for _, call := range found {
			require.Equal(t, found[0].Input, call.Input)
			require.Equal(t, *s.Intent, call.Result.PaymentIntentID)
			require.Equal(t, *s.Session, call.Result.PaymentSessionID)
		}
	}
	fx.failCurrent(checkoutCommitState(t, obs, session))
	return fx
}

func TestE2E_CheckoutReplacementTransactionFaults(t *testing.T) {
	for _, channel := range []string{"generic", "outlet", "point"} {
		t.Run(channel, func(t *testing.T) {
			var fx checkoutCommitFixture
			if channel == "generic" {
				fx = prepareGenericCommitFaultFixture(t)
			} else {
				fx = prepareLinkCommitFaultFixture(t, channel == "point")
			}
			for _, mode := range []string{"before_commit", "commit_rejected", "commit_ack_lost", "result_rollback", "result_ack_lost"} {
				if !t.Run(mode, func(t *testing.T) {
					before := checkoutCommitState(t, fx.observer, fx.session)
					require.Equal(t, "failed", before.State)
					require.Equal(t, "payment_pending", before.ContractStatus)
					require.Equal(t, 1, before.Claims)
					require.Zero(t, before.Exposure)
					rpcBefore, effectsBefore, entitlementsBefore := fx.counts()
					writesBefore := fx.writeRPCs()
					key := uuid.NewString()
					var remove func()
					if strings.HasSuffix(mode, "ack_lost") {
						fx.pool.observe = func() bool {
							s := checkoutCommitState(t, fx.observer, fx.session)
							return s.Attempts == before.Attempts+1 && ((mode == "commit_ack_lost" && s.State == "created") || (mode == "result_ack_lost" && s.State == "submitted"))
						}
					} else {
						remove = installCheckoutCommitFault(t, fx.db, mode)
					}
					lostBefore := fx.pool.lost
					faultErrorsBefore := len(fx.pool.trace.observed())
					err := fx.confirm(key)
					if remove != nil {
						remove()
					}
					fault := checkoutCommitState(t, fx.observer, fx.session)
					rpcFault, effectsFault, entitlementsFault := fx.counts()
					t.Logf("%s first response=%v attempts=%d effects=%d RPC=%d state=%s", mode, err, fault.Attempts, effectsFault, rpcFault, fault.State)
					require.Error(t, err)
					if strings.HasSuffix(mode, "ack_lost") {
						require.Equal(t, lostBefore+1, fx.pool.lost)
					} else {
						failedSQL := fx.pool.trace.observed()[faultErrorsBefore:]
						require.NotEmpty(t, failedSQL, "actual PostgreSQL error missing")
						for _, sql := range failedSQL {
							if mode == "before_commit" {
								require.NotEqual(t, "commit", sql)
								require.Contains(t, sql, "payment_attempt_items")
							} else {
								require.Equal(t, "commit", sql)
							}
						}
					}
					if mode == "before_commit" || mode == "commit_rejected" {
						require.Equal(t, before, fault)
						require.Equal(t, rpcBefore, rpcFault)
						require.Equal(t, effectsBefore, effectsFault)
						require.Equal(t, writesBefore, fx.writeRPCs())
					} else {
						require.Equal(t, before.Attempts+1, fault.Attempts)
						require.Equal(t, &before.AttemptID, fault.Predecessor)
						require.NotEqual(t, before.Key, fault.Key)
						if mode == "commit_ack_lost" {
							require.Equal(t, "created", fault.State)
							require.Nil(t, fault.Intent)
							require.Nil(t, fault.Session)
							require.Equal(t, effectsBefore, effectsFault)
							require.Equal(t, rpcBefore, rpcFault)
							require.Equal(t, writesBefore, fx.writeRPCs())
						} else {
							if mode == "result_rollback" {
								require.Equal(t, "created", fault.State)
								require.Nil(t, fault.Intent)
								require.Nil(t, fault.Session)
								require.Equal(t, before.ContractIntent, fault.ContractIntent)
								require.Equal(t, before.ContractSession, fault.ContractSession)
							} else {
								require.Equal(t, "submitted", fault.State)
								require.Equal(t, fault.Intent, fault.ContractIntent)
								require.Equal(t, fault.Session, fault.ContractSession)
							}
							require.Equal(t, effectsBefore+1, effectsFault)
							require.GreaterOrEqual(t, rpcFault, rpcBefore+1)
						}
					}
					require.Equal(t, entitlementsBefore, entitlementsFault)
					fx.fresh()
					require.NoError(t, fx.confirm(key), "same key must recover without a new command")
					after := checkoutCommitState(t, fx.observer, fx.session)
					rpcAfter, effectsAfter, entitlementsAfter := fx.counts()
					require.Equal(t, before.ContractID, after.ContractID)
					require.Equal(t, before.ContractCount, after.ContractCount)
					require.Equal(t, before.Attempts+1, after.Attempts)
					require.Equal(t, &before.AttemptID, after.Predecessor)
					require.Equal(t, "submitted", after.State)
					require.Equal(t, "payment_pending", after.ContractStatus)
					require.Equal(t, before.Exposure, after.Exposure)
					require.Equal(t, before.Claims, after.Claims)
					require.Equal(t, before.ActiveClaimID, after.ActiveClaimID)
					require.Equal(t, after.Intent, after.ContractIntent)
					require.Equal(t, after.Session, after.ContractSession)
					require.False(t, after.Entitlement)
					require.Equal(t, effectsBefore+1, effectsAfter)
					require.Equal(t, entitlementsBefore, entitlementsAfter)
					if fault.Attempts == after.Attempts {
						require.Equal(t, fault.AttemptID, after.AttemptID)
						require.Equal(t, fault.Key, after.Key)
						require.Equal(t, fault.Fingerprint, after.Fingerprint)
					}
					if mode == "result_ack_lost" {
						require.Equal(t, fault.Intent, after.Intent)
						require.Equal(t, fault.Session, after.Session)
					}
					fx.verifyFC(after)
					require.NoError(t, fx.confirm(key))
					require.Equal(t, after, checkoutCommitState(t, fx.observer, fx.session))
					_, replayedEffects, _ := fx.counts()
					require.Equal(t, effectsAfter, replayedEffects)
					t.Logf("%s recovered attempts=%d effects=%d create_rpc=%d key=%s", mode, after.Attempts, effectsAfter, rpcAfter, after.Key)
					fx.failCurrent(after)
				}) {
					return
				}
			}
		})
	}
}

// Initial confirmation uses the existing Saga, not the replacement path. A
// serialization failure while writing the first immutable attempt must roll
// back that local financial transaction and leave recoverable Saga identity.
func TestE2E_InitialCheckoutAttemptPreCommitRollback(t *testing.T) {
	resetDatabase(t)
	ext := newExternalCustomer(t)
	tr := &checkoutCommitTrace{}
	p := &checkoutCommitFaultPool{Pool: newCommitFaultPool(t, testDB, tr), trace: tr}
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: ext, pool: p})
	seed := seedInitialPaymentCheckout(t, h, ext)
	input := confirmInputForSeed(seed)
	input.IdempotencyKey = "initial-rollback-fixed-key"
	obs := independentCommitObserver(t, testDB)
	remove := installCheckoutCommitFault(t, testDB, "initial_before_commit")
	_, err := h.CheckoutSession.Confirm(h.ctx, input)
	remove()
	t.Logf("first confirmation returned %v", err)
	require.NotEmpty(t, tr.observed())
	for _, sql := range tr.observed() {
		require.Contains(t, sql, "payment_attempt_items")
		require.NotEqual(t, "commit", sql)
	}
	var attempts, contracts, claims int
	var exposure int64
	require.NoError(t, obs.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bnpl.payment_attempts WHERE purpose='checkout_first_installment'),(SELECT count(*) FROM bnpl.contracts WHERE decision_id=s.decision_id),(SELECT count(*) FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=s.id AND released_at IS NULL),(SELECT coalesce(sum(exposure_amount_minor),0) FROM bnpl.credit_accounts WHERE customer_id=s.customer_id) FROM bnpl.checkout_sessions s WHERE s.id=$1`, seed.Session.ID).Scan(&attempts, &contracts, &claims, &exposure))
	require.Zero(t, attempts)
	require.Zero(t, contracts)
	require.Equal(t, 1, claims)
	require.Zero(t, exposure)
	require.Zero(t, h.fc.committedPaymentCount())
	require.Zero(t, h.fc.committedEntitlementCount())
	sagaID := h.findSagaID(seed.Session.ID)
	p.Pool = newCommitFaultPool(t, testDB, tr)
	h.driveWithExecutor(h.newWorkerExecutor("initial-rollback-recovery-worker"), sagaID)
	recovered, err := h.CheckoutSession.Confirm(h.ctx, input)
	require.NoError(t, err)
	require.True(t, recovered.PaymentRequired)
	after := checkoutCommitState(t, obs, seed.Session.ID)
	require.Equal(t, 1, after.Attempts)
	require.Equal(t, 1, after.ContractCount)
	require.Nil(t, after.Predecessor)
	require.Equal(t, 1, after.Claims)
	require.Zero(t, after.Exposure)
	require.False(t, after.Entitlement)
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.Zero(t, h.fc.committedEntitlementCount())
	require.Equal(t, sagaID, h.findSagaID(seed.Session.ID))
	_, err = h.CheckoutSession.Confirm(h.ctx, input)
	require.NoError(t, err)
	require.Equal(t, after, checkoutCommitState(t, obs, seed.Session.ID))
	require.Equal(t, 1, h.fc.committedPaymentCount())
}
