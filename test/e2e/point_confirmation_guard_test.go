//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	settlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// pointConfirmationRPCObserver forwards every call to the configured fake FC
// transport. Only observation is added; real BNPL repositories, use cases,
// permission middleware, and the fake's own contract behavior are unchanged.
type pointConfirmationBarrier struct {
	entered chan struct{}
	release chan struct{}
}

type pointConfirmationRPCObserver struct {
	checkoutpayment.Client
	settlement.BusinessSettlementClient
	writes      atomic.Int64
	destination atomic.Pointer[model.SettlementDestinationReference]
	gate        atomic.Pointer[pointConfirmationBarrier]
}

// ReadSettlementDestination simulates a provider-side destination revision
// change only when requested by the test; the normal result is delegated.
func (c *pointConfirmationRPCObserver) ReadSettlementDestination(ctx context.Context, merchant model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	if override := c.destination.Load(); override != nil {
		return *override, nil
	}

	observed, err := c.Client.ReadSettlementDestination(ctx, merchant)
	if err != nil {
		return model.SettlementDestinationReference{}, err
	}

	// Pause after the external observation and before the final authoritative
	// local transaction. The test mutates real domain state on another connection.
	if gate := c.gate.Swap(nil); gate != nil {
		close(gate.entered)
		select {
		case <-gate.release:
		case <-ctx.Done():
			return model.SettlementDestinationReference{}, ctx.Err()
		}
	}

	return observed, nil
}

func (c *pointConfirmationRPCObserver) PrepareCollectionObligation(ctx context.Context, in checkoutpayment.PrepareCollectionObligationInput) (checkoutpayment.PrepareCollectionObligationResult, error) {
	c.writes.Add(1)
	return c.Client.PrepareCollectionObligation(ctx, in)
}

func (c *pointConfirmationRPCObserver) CreateCheckoutPayment(ctx context.Context, in checkoutpayment.CreateCheckoutPaymentInput) (checkoutpayment.CreateCheckoutPaymentResult, error) {
	c.writes.Add(1)
	return c.Client.CreateCheckoutPayment(ctx, in)
}

func (c *pointConfirmationRPCObserver) RecordMerchantEntitlement(ctx context.Context, in checkoutpayment.RecordMerchantEntitlementInput) (checkoutpayment.RecordMerchantEntitlementResult, error) {
	c.writes.Add(1)
	return c.Client.RecordMerchantEntitlement(ctx, in)
}

func (c *pointConfirmationRPCObserver) ActivateNewPosition(ctx context.Context, in settlement.NewPositionCommand) (settlement.SettlementPosition, error) {
	c.writes.Add(1)
	return c.BusinessSettlementClient.ActivateNewPosition(ctx, in)
}

func (c *pointConfirmationRPCObserver) RequestSettlement(ctx context.Context, in settlement.SettlementCommand) (settlement.SettlementAcceptance, error) {
	c.writes.Add(1)
	return c.BusinessSettlementClient.RequestSettlement(ctx, in)
}

type pointConfirmationEffects struct {
	Contracts, Attempts, IntentBindings, Claims, PointConfirmations              int64
	FinancialCommands, Entitlements, SettlementPlans, SettlementShares, Exposure int64
}

func observePointConfirmationEffects(t *testing.T, ctx context.Context, db *pgxpool.Pool) pointConfirmationEffects {
	t.Helper()
	var out pointConfirmationEffects
	require.NoError(t, db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM bnpl.contracts),
		(SELECT count(*) FROM bnpl.payment_attempts),
		(SELECT count(*) FROM bnpl.payment_attempts WHERE financial_payment_intent_id IS NOT NULL),
		(SELECT count(*) FROM bnpl.credit_owner_checkout_claims),
		(SELECT count(*) FROM bnpl.point_checkout_financial_confirmations),
		(SELECT count(*) FROM bnpl.financial_command_executions),
		(SELECT count(*) FROM bnpl.contracts WHERE financial_merchant_entitlement_id IS NOT NULL),
		(SELECT count(*) FROM bnpl.merchant_settlement_plans),
		(SELECT count(*) FROM bnpl.merchant_settlement_installments),
		(SELECT COALESCE(sum(exposure_amount_minor),0)::bigint FROM bnpl.credit_accounts)`).Scan(
		&out.Contracts,
		&out.Attempts,
		&out.IntentBindings,
		&out.Claims,
		&out.PointConfirmations,
		&out.FinancialCommands,
		&out.Entitlements,
		&out.SettlementPlans,
		&out.SettlementShares,
		&out.Exposure,
	))

	return out
}

// assertPointConfirmationBlocked executes the actual HTTP command in the
// invalid interval and reads durable state through the independent admin pool.
func assertPointConfirmationBlocked(
	t *testing.T,
	ctx context.Context,
	engine *gin.Engine,
	db *pgxpool.Pool,
	fc *pointConfirmationRPCObserver,
	auth map[string]string,
	path string,
	generation int,
	status int,
	code cerr.Code,
) {
	t.Helper()
	before := observePointConfirmationEffects(t, ctx, db)
	beforeWrites := fc.writes.Load()
	req := httptest.NewRequest(http.MethodPost, path+"/confirm", strings.NewReader(fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation)))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range withNewCommand(auth) {
		req.Header.Set(key, value)
	}
	res := httptest.NewRecorder()
	engine.ServeHTTP(res, req)
	require.Equal(t, before, observePointConfirmationEffects(t, ctx, db), "rejected confirmation must create no financial state")
	require.Equal(t, beforeWrites, fc.writes.Load(), "rejected confirmation must send no financial write RPC")
	require.Equal(t, status, res.Code, res.Body.String())
	var body serdser.ErrorResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.EqualValues(t, code, body.Code)
}

// startPointConfirmationAtObservation controls the order of two real HTTP
// operations without sleeps or replacing BNPL transaction code.
func startPointConfirmationAtObservation(
	t *testing.T,
	ctx context.Context,
	engine *gin.Engine,
	fc *pointConfirmationRPCObserver,
	auth map[string]string,
	path string,
	generation int,
) (func(), <-chan *httptest.ResponseRecorder) {
	t.Helper()
	gate := &pointConfirmationBarrier{entered: make(chan struct{}), release: make(chan struct{})}
	require.True(t, fc.gate.CompareAndSwap(nil, gate))
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	received := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequestWithContext(callCtx, http.MethodPost, path+"/confirm", strings.NewReader(fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation)))
		req.Header.Set("Content-Type", "application/json")
		for key, value := range auth {
			req.Header.Set(key, value)
		}
		result := httptest.NewRecorder()
		engine.ServeHTTP(result, req)
		received <- result
	}()
	t.Cleanup(func() { cancel(); fc.gate.CompareAndSwap(gate, nil) })
	select {
	case <-gate.entered:
	case <-callCtx.Done():
		t.Fatal("confirmation did not reach provider readiness observation")
	}
	return func() { close(gate.release) }, received
}

func finishPointConfirmationRace(t *testing.T, ctx context.Context, release func(), received <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	release()
	select {
	case result := <-received:
		return result
	case <-ctx.Done():
		t.Fatal("confirmation race did not finish")
	case <-time.After(20 * time.Second):
		t.Fatal("confirmation race timed out")
	}
	return nil
}

// TestE2E_PointConfirmationRejectsSupersededPlan uses the existing published
// Point fixture, then obtains a real approved offer. The conflicting change
// is the ordinary publish/activate API, not a direct SQL status update.
func TestE2E_PointConfirmationRejectsSupersededPlan(t *testing.T) {
	fx := activatePublishedPointLinkFixture(t, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	buyer := prepareFakeProviderCheckoutCredit(ctx, t, fx.app, fx.db, fx.profile)
	fc := &pointConfirmationRPCObserver{Client: fx.app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc}
	fx.app.External.CheckoutPaymentClient = fc
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	router := newFakeProviderEngine(t, fx.app)
	client := onboardingHTTP{t: t, router: router}
	auth := authHeaders(buyer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	base := "/api/v1/payment-links/"
	session := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: withNewCommand(auth), status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	path := base + "checkout-sessions/" + session.Token
	offer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: withNewCommand(auth), status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), session.EvaluationGeneration)})
	require.NotNil(t, offer.Offer)
	require.Equal(t, "approved", string(offer.Offer.Outcome))
	var decision model.DecisionID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, session.Token).Scan(&decision))

	admin := onboardingCommand(localFakeProviderActor(permission.FinancingPlansManageAny))
	planPath := "/admin/financing-plans/" + fx.plan.String()
	var newVersion struct {
		Data struct {
			ID model.FinancingPlanVersionID `json:"id"`
		} `json:"data"`
	}
	client.decode(client.post(planPath+"/versions", withNewCommand(admin), map[string]any{"installment_count": 4, "initial_payment_required": true}, http.StatusCreated), &newVersion)
	require.NotEqual(t, fx.planVersion, newVersion.Data.ID)
	versionPath := planPath + "/versions/" + newVersion.Data.ID.String()
	client.post(versionPath+"/publish", withNewCommand(admin), nil, http.StatusOK)
	client.post(versionPath+"/activate", withNewCommand(admin), nil, http.StatusOK)
	var current model.FinancingPlanVersionID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v ON v.plan_id=p.id AND v.version=p.current_version WHERE p.id=$1`, fx.plan).Scan(&current))
	require.Equal(t, newVersion.Data.ID, current)

	read := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.False(t, read.NewCommitmentAllowed)
	require.NotNil(t, read.Offer)
	require.Equal(t, "approved", string(read.Offer.Outcome))
	assertPointConfirmationBlocked(t, ctx, router, fx.db, fc, auth, path, offer.EvaluationGeneration, http.StatusForbidden, cerr.CodeForbidden)
	var retained model.DecisionID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, session.Token).Scan(&retained))
	require.Equal(t, decision, retained)
}

// TestE2E_PointConfirmationRejectsExpiredAgreement gives an unsigned
// fixture draft a real validity window before issuing and acknowledging it.
// Expiry occurs by the actual clock; no signed row or evidence is mutated.
func TestE2E_PointConfirmationRejectsExpiredAgreement(t *testing.T) {
	fx := activatePublishedPointLinkFixtureWithValidity(t, 15*time.Second, "pay_in_4_upfront")
	require.NotNil(t, fx.annexValidTo)
	ctx := fakeProviderCheckoutContext(t)
	buyer := prepareFakeProviderCheckoutCredit(ctx, t, fx.app, fx.db, fx.profile)
	fc := &pointConfirmationRPCObserver{Client: fx.app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc}
	fx.app.External.CheckoutPaymentClient = fc
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	router := newFakeProviderEngine(t, fx.app)
	auth := authHeaders(buyer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	base := "/api/v1/payment-links/"
	require.True(t, fx.app.Infrastructure.Clock.Now().UTC().Before(*fx.annexValidTo), "must obtain the offer before expiry")
	session := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: withNewCommand(auth), status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	path := base + "checkout-sessions/" + session.Token
	offer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: withNewCommand(auth), status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), session.EvaluationGeneration)})
	require.NotNil(t, offer.Offer)
	require.Equal(t, "approved", string(offer.Offer.Outcome))
	require.True(t, fx.app.Infrastructure.Clock.Now().UTC().Before(*fx.annexValidTo))
	require.Eventually(t, func() bool { return !fx.app.Infrastructure.Clock.Now().UTC().Before(*fx.annexValidTo) }, 20*time.Second, 100*time.Millisecond)
	state := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.False(t, state.NewCommitmentAllowed)
	require.NotNil(t, state.Offer)
	require.Equal(t, "approved", string(state.Offer.Outcome))
	assertPointConfirmationBlocked(t, ctx, router, fx.db, fc, auth, path, offer.EvaluationGeneration, http.StatusForbidden, cerr.CodeForbidden)
}
