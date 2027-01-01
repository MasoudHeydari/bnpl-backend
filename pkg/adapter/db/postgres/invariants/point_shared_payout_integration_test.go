//go:build development && integration

package invariants

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	coremock "github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

// A real outlet-free published Point, genuine confirmation claim and confirmed
// initial payment create the same entitlement/schedule as the other channels.
// This integration test then runs the actual scheduled settlement entrypoint
// with the official FC interface, never the legacy payout simulator.
func TestPostgreSQLPointUpfrontPurchaseUsesSharedPayoutWorker(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
	purchase := fx.seedNewCustomerPurchase(t, "point-shared-payout", false)
	payment, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	out, err := payment.Process(fx.f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, out.Result)
	fx.requireInitialRaceSuccess(t, purchase, input.EventOccurredAt)
	requireSharedPointPayout(t, fx, purchase)
}

func TestPostgreSQLPointNoUpfrontPurchaseUsesSharedPayoutWorker(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, false, true)
	purchase := fx.seedNewCustomerPurchase(t, "point-shared-no-upfront-payout", false, true)
	ctx := trace.WithCorrelationID(trace.WithTraceID(fx.f.ctx, "trace-point-no-upfront"), "corr-point-no-upfront")
	out, err := fx.contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
	require.NoError(t, err)
	require.False(t, out.PaymentRequired)
	var state string
	var exposure int64
	var attempts, scheduled int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT c.status,a.exposure_amount_minor FROM contracts c JOIN credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1`, purchase.claim.ContractID).Scan(&state, &exposure))
	require.Equal(t, "active", state)
	require.Equal(t, int64(5_000_000), exposure)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM payment_attempts WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&attempts))
	require.Zero(t, attempts)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM installments WHERE contract_id=$1 AND status='scheduled'`, purchase.claim.ContractID).Scan(&scheduled))
	require.Equal(t, 3, scheduled)
	require.Equal(t, int64(1), fx.entitlement.calls.Load())
	requireSharedPointPayout(t, fx, purchase)
}

// TestPostgreSQLPointAdministrativeHoldFencesFinancialDispatch exercises the
// real UseCase, command journal and PostgreSQL transactions. The FC client is
// an isolated test provider whose response waits after the dispatch commits.
func TestPostgreSQLPointAdministrativeHoldFencesFinancialDispatch(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, false, true)
	first := fx.seedNewCustomerPurchase(t, "point-first-dispatch-before-hold", false, true)
	second := fx.seedNewCustomerPurchase(t, "point-first-dispatch-after-hold", false, true)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	fx.entitlement.arrived, fx.entitlement.release = arrived, release
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	ctx, cancel := context.WithTimeout(trace.WithCorrelationID(trace.WithTraceID(fx.f.ctx, "trace-dispatch-hold"), "corr-dispatch-hold"), 30*time.Second)
	defer cancel()
	before := make(chan error, 1)
	go func() { _, err := fx.contractUC.SubmitPointCheckoutConfirmation(ctx, first.claim); before <- err }()
	select {
	case <-arrived:
	case err := <-before:
		t.Fatalf("first dispatch terminated early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+first.claim.ContractID.String()))
	var status string
	var hasToken bool
	require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, "SELECT status,dispatch_tokens <> '{}'::jsonb FROM financial_command_executions WHERE command_id=$1", commandID).Scan(&status, &hasToken))
	require.Equal(t, "dispatching", status)
	require.True(t, hasToken)
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := merchantacceptancepointrp.New().Tx(tx)
		point, err := q.GetByID(ctx, fx.scope.MerchantProfileID, fx.scope.AcceptancePointID)
		if err != nil {
			return err
		}
		event, err := point.NewTransition(model.SuspendedAcceptancePointStatus, model.SubjectID(uuid.New()), uuid.New(), time.Now().UTC().Truncate(time.Microsecond))
		if err != nil {
			return err
		}
		event, err = pointfixture.WithDecision(ctx, tx, event)
		if err != nil {
			return err
		}
		if err = q.RecordTransition(ctx, event); err != nil {
			return err
		}
		return q.RecordChannelSuspension(ctx, model.PointChannelSuspension{
			DecisionID: event.DecisionID, PointID: point.ID, ProfileID: point.MerchantProfileID, MerchantID: point.SalesChannel.ExternalMerchantID, ChannelID: point.SalesChannel.ID,
			PointRevision: event.Revision, Actor: event.Actor, Tenant: event.ActorTenant, Context: event.ActorContext, PublicReason: event.PublicReason, CreatedAt: event.OccurredAt,
		})
	}))
	after := make(chan error, 1)
	go func() { _, err := fx.contractUC.SubmitPointCheckoutConfirmation(ctx, second.claim); after <- err }()
	select {
	case err := <-after:
		require.Error(t, err)
	case <-arrived:
		t.Fatal("a fresh instruction reached FC after the hold committed")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Equal(t, int64(1), fx.entitlement.calls.Load())
	close(release)
	released = true
	select {
	case err := <-before:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, check := range []struct {
		id     model.ContractID
		state  string
		funded bool
	}{{first.claim.ContractID, "active", true}, {second.claim.ContractID, "payment_pending", false}} {
		var state string
		var recognized bool
		var exposure int64
		require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT c.status,c.financial_merchant_entitlement_id IS NOT NULL,a.exposure_amount_minor FROM contracts c JOIN credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1`, check.id).Scan(&state, &recognized, &exposure))
		require.Equal(t, check.state, state)
		require.Equal(t, check.funded, recognized)
		if check.funded {
			require.EqualValues(t, 5_000_000, exposure)
		}
	}
	require.Equal(t, int64(1), fx.entitlement.calls.Load())
}

func requireSharedPointPayout(t *testing.T, fx *pointTerminalRecoveryFixture, purchase pointTerminalPurchase) {
	t.Helper()
	var installment model.MerchantSettlementInstallmentID
	var due time.Time
	var amount int64
	var entitlement model.ExternalMerchantEntitlementID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT i.id,i.due_at,i.amount_minor,c.financial_merchant_entitlement_id FROM merchant_settlement_installments i JOIN merchant_settlement_plans p ON p.id=i.plan_id JOIN contracts c ON c.id=p.contract_id WHERE c.id=$1 AND c.point_checkout_session_id IS NOT NULL AND c.merchant_outlet_id IS NULL`, purchase.claim.ContractID).Scan(&installment, &due, &amount, &entitlement))
	require.Positive(t, amount)
	clk := adapterclock.NewFixed(due.Add(time.Hour), time.UTC)
	allocations := checkoutdecisionallocationrp.New()
	registry, err := dynamicpolicy.NewRegistry(merchantcommission.Family(), settlementpolicy.Family())
	require.NoError(t, err)
	managed, err := policymanagementuc.NewRuntime(managedpolicyrp.New(), registry, clk, allocations, financingplanrp.New())
	require.NoError(t, err)
	planner, err := merchantsettlementuc.New(fx.f.runtime, merchantcommissionrp.New(), merchantsettlementplanrp.New(), merchantsettlementinstallmentrp.New(), merchantsettlementadjustmentrp.New(), contractrp.New(), merchantprofilerp.New(), allocations, agreementrp.New(), managed, managed, managed, coremock.NewMerchantSettlementClient(t), coremock.NewMerchantSettlementRecoveryStatusClient(t), clk, lognoop.New(), merchantsettlementuc.Settings{BatchSize: 25, ClaimLease: time.Minute, ClaimOwner: "point-shared-payout"})
	require.NoError(t, err)
	// Run an independent worker while the first worker's RPC is in flight.
	// The second transaction must not claim or dispatch the same tranche.
	other, err := merchantsettlementuc.New(fx.f.runtime, merchantcommissionrp.New(), merchantsettlementplanrp.New(), merchantsettlementinstallmentrp.New(), merchantsettlementadjustmentrp.New(), contractrp.New(), merchantprofilerp.New(), allocations, agreementrp.New(), managed, managed, managed, coremock.NewMerchantSettlementClient(t), coremock.NewMerchantSettlementRecoveryStatusClient(t), clk, lognoop.New(), merchantsettlementuc.Settings{BatchSize: 25, ClaimLease: time.Minute, ClaimOwner: "point-shared-concurrent", ReconcileDelay: time.Minute})
	require.NoError(t, err)
	var lifecycle *merchantsettlementuc.SettlementLifecycle
	peer := coremock.NewMerchantBusinessSettlementClient(t)
	position := extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 8}
	peer.EXPECT().LookupSettlementPosition(testifymock.Anything, entitlement).Return(extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: position}, nil).Once()
	accepted := extmerchantsettlement.SettlementAcceptance{AllocationID: uuid.NewString(), PayoutID: uuid.NewString(), PayoutAttemptID: uuid.NewString()}
	peer.EXPECT().RequestSettlement(testifymock.Anything, testifymock.Anything).RunAndReturn(func(_ context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
		require.Equal(t, fx.scope.ExternalMerchantID, in.MerchantID)
		require.Equal(t, entitlement.String(), in.EntitlementID)
		require.Equal(t, purchase.claim.ContractID.String(), in.SourceID)
		require.Equal(t, purchase.claim.Destination, in.Destination)
		require.Equal(t, position, in.Position)
		require.Equal(t, amount, in.AmountMinor)
		var state string
		require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, "SELECT status FROM merchant_settlement_installments WHERE id=$1", installment).Scan(&state))
		require.Equal(t, "sent", state)
		concurrent, err := other.ProcessDue(fx.f.ctx, lifecycle)
		require.NoError(t, err)
		require.Zero(t, concurrent.Claimed)
		require.Zero(t, concurrent.Reconciled)
		return accepted, nil
	}).Once()
	occurred := clk.Now()
	peer.EXPECT().GetSettlementPayoutStatus(testifymock.Anything, uuid.MustParse(accepted.PayoutID)).Return(extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutSucceeded, ChangedAt: &occurred}, nil).Once()
	lifecycle, err = merchantsettlementuc.NewSettlementLifecycle(fx.f.runtime, commandreceiptrp.New(), financialcommandexecutionrp.New(), clk, peer, "fixture-payout-provider")
	require.NoError(t, err)
	result, err := planner.ProcessDue(fx.f.ctx, lifecycle)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Succeeded)
	var state, allocation, payout, planState string
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT i.status,i.financial_settlement_allocation_id,i.financial_settlement_instruction_id,p.status FROM merchant_settlement_installments i JOIN merchant_settlement_plans p ON p.id=i.plan_id WHERE i.id=$1`, installment).Scan(&state, &allocation, &payout, &planState))
	require.Equal(t, "succeeded", state)
	require.Equal(t, accepted.AllocationID, allocation)
	require.Equal(t, accepted.PayoutID, payout)
	require.Equal(t, "completed", planState)
	peer.AssertNumberOfCalls(t, "RequestSettlement", 1)
	peer.AssertNumberOfCalls(t, "ActivateNewPosition", 0)
}

// Verify the entire branchless financial path with the project's stateful FC
// fake and real PostgreSQL. Only the test merchant/destination fixture keys
// are substituted; the fake's behavior, RPC contracts and domain stay intact.
func TestPostgreSQLPointPurchasesSettleThroughOfficialFake(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, false, true)
	raw, err := os.ReadFile("../../../../../configs/fakes/financial-core.yaml")
	require.NoError(t, err)
	original := "merchant_id: 11111111-1111-4111-8111-111111111111\n            response:\n              ready:\n                destination_id: 64bc227b-e390-4f13-bd9d-efe656bd11e2\n                destination_version: '1'"
	require.Contains(t, string(raw), original)
	modified := fmt.Sprintf("merchant_id: %s\n            response:\n              ready:\n                destination_id: %s\n                destination_version: '%d'", fx.scope.ExternalMerchantID, fx.proof.SettlementDestination.ID, fx.proof.SettlementDestination.Version)
	fixture := filepath.Join(t.TempDir(), "financial-core.yaml")
	require.NoError(t, os.WriteFile(fixture, []byte(strings.Replace(string(raw), original, modified, 1)), 0o600))
	clk := adapterclock.NewFixed(time.Now().UTC(), time.UTC)
	peer, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, &clk, fixture, "")
	require.NoError(t, err)
	contractUC := newPointPaymentContractUseCase(t, fx.f, peer)
	ctx := trace.WithCorrelationID(trace.WithTraceID(fx.f.ctx, "trace-point-official-fake"), "corr-point-official-fake")
	var entitlements []model.ExternalMerchantEntitlementID
	var contracts []model.ContractID
	var due time.Time
	for i := range 2 {
		purchase := fx.seedNewCustomerPurchase(t, fmt.Sprintf("point-official-fake-%d", i), false, true)
		clk.Time = time.Now().UTC()
		out, err := contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
		require.NoError(t, err)
		require.False(t, out.PaymentRequired)
		var entitlement model.ExternalMerchantEntitlementID
		var state string
		var installmentDue time.Time
		require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT c.status,c.financial_merchant_entitlement_id,i.due_at FROM contracts c JOIN merchant_settlement_plans p ON p.contract_id=c.id JOIN merchant_settlement_installments i ON i.plan_id=p.id WHERE c.id=$1`, purchase.claim.ContractID).Scan(&state, &entitlement, &installmentDue))
		require.Equal(t, "active", state)
		if installmentDue.After(due) {
			due = installmentDue
		}
		entitlements = append(entitlements, entitlement)
		contracts = append(contracts, purchase.claim.ContractID)
	}
	require.NotEqual(t, entitlements[0], entitlements[1])
	clk.Time = due.Add(time.Hour)
	allocations := checkoutdecisionallocationrp.New()
	registry, err := dynamicpolicy.NewRegistry(merchantcommission.Family(), settlementpolicy.Family())
	require.NoError(t, err)
	managed, err := policymanagementuc.NewRuntime(managedpolicyrp.New(), registry, &clk, allocations, financingplanrp.New())
	require.NoError(t, err)
	planner, err := merchantsettlementuc.New(fx.f.runtime, merchantcommissionrp.New(), merchantsettlementplanrp.New(), merchantsettlementinstallmentrp.New(), merchantsettlementadjustmentrp.New(), contractrp.New(), merchantprofilerp.New(), allocations, agreementrp.New(), managed, managed, managed, coremock.NewMerchantSettlementClient(t), coremock.NewMerchantSettlementRecoveryStatusClient(t), &clk, lognoop.New(), merchantsettlementuc.Settings{BatchSize: 25, ClaimLease: time.Minute, ClaimOwner: "point-official-fake-worker"})
	require.NoError(t, err)
	lifecycle, err := merchantsettlementuc.NewSettlementLifecycle(fx.f.runtime, commandreceiptrp.New(), financialcommandexecutionrp.New(), &clk, peer, "bnpl-local-settlement-success")
	require.NoError(t, err)
	result, err := planner.ProcessDue(ctx, lifecycle)
	require.NoError(t, err)
	require.Equal(t, 2, result.Claimed)
	require.Equal(t, 2, result.Succeeded)
	var position uuid.UUID
	for i, entitlement := range entitlements {
		lookup, err := peer.LookupSettlementPosition(ctx, entitlement)
		require.NoError(t, err)
		require.Equal(t, extmerchantsettlement.PositionLookupActive, lookup.Outcome)
		if position == uuid.Nil {
			position = lookup.Position.ID
		}
		require.Equal(t, position, lookup.Position.ID)
		var state, allocation, payout, attempt string
		require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT i.status,i.financial_settlement_allocation_id,i.financial_settlement_instruction_id,i.financial_settlement_attempt_id FROM merchant_settlement_installments i JOIN merchant_settlement_plans p ON p.id=i.plan_id WHERE p.contract_id=$1`, contracts[i]).Scan(&state, &allocation, &payout, &attempt))
		require.Equal(t, "succeeded", state)
		observed, err := peer.GetSettlementPayoutStatus(ctx, uuid.MustParse(payout))
		require.NoError(t, err)
		require.Equal(t, extmerchantsettlement.PayoutSucceeded, observed.Status)
		require.Equal(t, allocation, observed.AllocationID.String())
		require.NotNil(t, observed.AttemptID)
		require.Equal(t, attempt, observed.AttemptID.String())
	}
	var activations, payouts int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE operation='merchant_settlement.activate_new_position' AND status='succeeded'), count(*) FILTER(WHERE operation='merchant_settlement.request' AND status='succeeded') FROM financial_command_executions`).Scan(&activations, &payouts))
	require.Equal(t, 1, activations)
	require.Equal(t, 2, payouts)
}
