//go:build development && integration

package invariants

import (
	"context"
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
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	coremock "github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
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
