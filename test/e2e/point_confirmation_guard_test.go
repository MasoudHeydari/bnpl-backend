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
	req := httptest.NewRequest(http.MethodPost, path+"/confirm", strings.NewReader(fmt.Sprintf(`{"evaluation_generation":%d}`, generation)))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range withNewCommand(auth) {
		req.Header.Set(key, value)
	}
	res := httptest.NewRecorder()
	engine.ServeHTTP(res, req)
	require.Equal(t, status, res.Code, res.Body.String())
	var body serdser.ErrorResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.EqualValues(t, code, body.Code)
	require.Equal(t, before, observePointConfirmationEffects(t, ctx, db), "rejected confirmation must create no financial state")
	require.Equal(t, beforeWrites, fc.writes.Load(), "rejected confirmation must send no financial write RPC")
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
		req := httptest.NewRequestWithContext(callCtx, http.MethodPost, path+"/confirm", strings.NewReader(fmt.Sprintf(`{"evaluation_generation":%d}`, generation)))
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
