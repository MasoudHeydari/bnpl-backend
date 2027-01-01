//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLSettlement_CheckoutCompletionHold(t *testing.T) {
	for _, status := range []model.CheckoutSessionStatus{model.VerifyPendingCheckoutSessionStatus, model.CancellationPendingCheckoutSessionStatus, ""} {
		t.Run(string(status), func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "held-checkout", f.client)
			contract := f.contractWithCheckoutStatus(t, testGrossAmountMinor, status)
			f.activate(t, uc, contract)
			seedRefundWorkerEntitlement(t, f, contract)
			original := f.installments(t, contract.ID)[0]
			f.clock.Set(original.DueAt.Add(time.Hour))
			peer := &refundClaimPeer{observedAt: f.clock.Now(), pointTestPeer: pointTestPeer{
				lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive},
			}}
			worker, err := NewSettlementLifecycle(
				f.pool,
				commandreceiptrp.New(),
				financialcommandexecutionrp.New(),
				f.clock,
				peer,
				"fixture-provider",
			)
			require.NoError(t, err)
			result, err := uc.ProcessDue(f.ctx, worker)
			require.NoError(t, err)
			require.Zero(t, result.Claimed, "commercially unfinished checkout must not enter the payout queue")
			require.Empty(t, peer.lookupCalls)
			require.Empty(t, peer.positionCalls)
			require.Empty(t, peer.requests)
			requireNoPayoutJournal(t, f, original.ID)
			require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, f.installments(t, contract.ID)[0].Status)
		})
	}
}

// A fresh claim never authorizes a sale in an incomplete checkout. If an old
// claim nevertheless exists (crash, stale worker, pre-gate state), the final
// domain fence must still refuse it, without spending a financial write token.
func TestPostgreSQLSettlement_CheckoutCompletionRejectsStaleClaim(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "held-checkout", f.client)
	contract := f.contractWithCheckoutStatus(t, testGrossAmountMinor, model.VerifyPendingCheckoutSessionStatus)
	f.activate(t, uc, contract)
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	original := f.installments(t, contract.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	// Simulate a pre-existing claim without bypassing the actual dispatch path.
	f.exec(t, `UPDATE merchant_settlement_installments
SET status='claimed',claim_owner='held-checkout',claim_until=$2,claim_generation=claim_generation+1
WHERE id=$1`, original.ID, f.clock.Now().Add(time.Hour))
	claimed := f.installments(t, contract.ID)[0]
	// This is the ordinary verification timeout state transition, without any
	// fabricated cancellation, credit release or change to entitlement.
	f.exec(t, `UPDATE checkout_sessions SET status='cancellation_pending',cancellation_pending_at=$2,updated_at=$2
WHERE contract_id=$1 AND status='verify_pending' AND verification_deadline_at<=$2`, contract.ID, f.clock.Now())
	peer := &refundClaimPeer{observedAt: f.clock.Now()}
	worker, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	var result ProcessResult
	require.Error(t, uc.dispatchSharedClaim(f.ctx, worker, claimed, &result))
	require.Equal(t, 1, result.Released)
	require.Empty(t, peer.lookupCalls)
	require.Empty(t, peer.positionCalls)
	require.Empty(t, peer.requests)
	requireNoPayoutJournal(t, f, original.ID)
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
	require.Zero(t, row.PreDispatchAttemptCount)
	require.Nil(t, row.NextDispatchAt)

	// Also challenge the first-write repository boundary itself; a direct
	// MarkSent cannot authorize such a claim even if a caller missed the guard.
	f.exec(t, `UPDATE merchant_settlement_installments
SET status='claimed',claim_owner='held-checkout',claim_until=$2,claim_generation=claim_generation+1
WHERE id=$1`, original.ID, f.clock.Now().Add(time.Hour))
	row = f.installments(t, contract.ID)[0]
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)
			_, err := installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
				ID: row.ID, ClaimOwner: "held-checkout", ClaimGeneration: row.ClaimGeneration,
				DispatchMerchantID: merchant.String(), DispatchEntitlementID: contract.FinancialMerchantEntitlementID.String(),
				ReconcileAt: f.clock.Now().Add(time.Hour), UpdatedAt: f.clock.Now(),
			})
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, f.installments(t, contract.ID)[0].Status)
}

// Test the real worker's position and payout authorization fences with a
// cancellation after the preflight read starts and the worker's lease expires.
// That legitimate cancellation can win before either first write commits.
func TestPostgreSQLSettlement_CheckoutCompletionFinalAuthorizationFence(t *testing.T) {
	for _, hasPosition := range []bool{false, true} {
		name := "position"
		if hasPosition {
			name = "payout"
		}

		t.Run(name, func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "dispatch-worker", f.client)
			contract := f.contract(t)
			f.activate(t, uc, contract)
			merchant := seedRefundWorkerEntitlement(t, f, contract)
			original := f.installments(t, contract.ID)[0]
			f.clock.Set(original.DueAt.Add(time.Hour))
			claimed, err := uc.claimDue(f.ctx)
			require.NoError(t, err)
			require.Len(t, claimed, 1)
			position := extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}
			if hasPosition {
				position = extmerchantsettlement.PositionLookupResult{
					Outcome:  extmerchantsettlement.PositionLookupActive,
					Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
				}
			}

			barrier, resume := make(chan struct{}), make(chan struct{})
			peer := &refundClaimPeer{pointTestPeer: pointTestPeer{lookupResult: position}, observedAt: f.clock.Now()}
			peer.beforeLookup = func(model.ExternalMerchantEntitlementID) {
				close(barrier)
				<-resume
			}
			worker, err := NewSettlementLifecycle(
				f.pool,
				commandreceiptrp.New(),
				financialcommandexecutionrp.New(),
				f.clock,
				peer,
				"fixture-provider",
			)
			require.NoError(t, err)
			var result ProcessResult
			done := make(chan error, 1)
			go func() { done <- uc.dispatchSharedClaim(f.ctx, worker, claimed[0], &result) }()
			<-barrier
			// Use the existing normal cancellation fence; the completed checkout
			// cannot legitimately re-enter verify_pending after verification.
			f.clock.Set(claimed[0].ClaimUntil.Add(time.Second))
			cancellation := f.useCase(t, "cancellation", f.client)
			cancelErr := startRecoveryTestCancellation(t, f, cancellation, contract.ID)
			close(resume)
			require.NoError(t, cancelErr)
			require.Error(t, <-done)
			require.Empty(t, peer.positionCalls)
			require.Empty(t, peer.requests)
			requireNoPayoutJournal(t, f, original.ID)
			key := activationIntent(PositionLookupIntent{ContractID: contract.ID, MerchantID: merchant, EntitlementID: *contract.FinancialMerchantEntitlementID}).Journal
			var executionCount int
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM financial_command_executions WHERE command_id=$1`, key.CommandID).Scan(&executionCount))
			require.Zero(t, executionCount, "a vetoed fresh activation must not leave a committed command or token")
		})
	}
}

func TestPostgreSQLSettlement_CheckoutCompletionAllChannels(t *testing.T) {
	for _, channel := range []model.PurchaseChannel{model.POSPurchaseChannel, model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel} {
		t.Run(string(channel), func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "completed-checkout", f.client)
			contract := f.contractWithCheckoutChannel(t, testGrossAmountMinor, channel, model.CompletedCheckoutSessionStatus)
			f.activate(t, uc, contract)
			seedRefundWorkerEntitlement(t, f, contract)
			original := f.installments(t, contract.ID)[0]
			f.clock.Set(original.DueAt.Add(time.Hour))
			peer := &refundClaimPeer{observedAt: f.clock.Now()}
			worker, err := NewSettlementLifecycle(
				f.pool,
				commandreceiptrp.New(),
				financialcommandexecutionrp.New(),
				f.clock,
				peer,
				"fixture-provider",
			)
			require.NoError(t, err)
			result, err := uc.ProcessDue(f.ctx, worker)
			require.NoError(t, err)
			require.Equal(t, 1, result.Claimed)
			require.Equal(t, 1, result.Sent)
			require.Len(t, peer.positionCalls, 1)
			require.Len(t, peer.requests, 1)
		})
	}
}
