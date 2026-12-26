//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type observedDispatchPeer struct {
	pointTestPeer
	inspect     func(extmerchantsettlement.SettlementCommand)
	observation extmerchantsettlement.PayoutStatusObservation
	statusReads int
}

func (p *observedDispatchPeer) RequestSettlement(ctx context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.inspect(in)
	return p.pointTestPeer.RequestSettlement(ctx, in)
}

func (p *observedDispatchPeer) GetSettlementPayoutStatus(_ context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	p.statusReads++
	if id != p.observation.PayoutID {
		return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
	}
	return p.observation, nil
}

func TestSharedWorkerDispatchUsesActualSchedulePostgreSQL(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		name := "accepted"
		if timeout {
			name = "timeout_recovery"
		}
		t.Run(name, func(t *testing.T) { verifySharedWorkerDispatch(t, timeout) })
	}
}

func verifySharedWorkerDispatch(t *testing.T, timeout bool) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "worker", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	plan := f.plan(t, contract.ID)
	rows := f.installments(t, contract.ID)
	require.NotEmpty(t, rows)
	f.clock.Set(rows[0].DueAt.Add(time.Hour))
	var merchant model.ExternalMerchantID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT external_merchant_id FROM merchant_profiles WHERE id=$1", f.merchant).Scan(&merchant))
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: f.clock.Now()}
	executions := financialcommandexecutionrp.New()
	receipts := commandreceiptrp.New()
	version := int64(1)
	input := extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: contract.ID.String(), SourceVersion: &version,
		ExternalMerchantID: merchant.String(), Currency: string(plan.Currency), SettlementDestination: &destination,
		MerchantPayableAmountMinor: int64(plan.GrossPurchaseAmountMinor), MerchantTransactionFeeAmountMinor: int64(plan.CommissionAmountMinor),
	}
	_, err := commandreceipt.RunExclusive(f.ctx, f.pool, executions,
		commandreceipt.ExecutionRequest{CommandID: commandreceipt.MerchantEntitlementCommandID(contract.ID), Operation: commandreceipt.MerchantEntitlementOperation, Clock: f.clock, Intent: input},
		func(context.Context) (commandreceipt.MerchantEntitlementEvidence, error) {
			return commandreceipt.MerchantEntitlementEvidence{MerchantEntitlementID: *contract.FinancialMerchantEntitlementID, RecognizedAt: f.clock.Now()}, nil
		})
	require.NoError(t, err)
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.NotEmpty(t, claimed)
	point := extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}
	peer := &observedDispatchPeer{pointTestPeer: pointTestPeer{failFirst: timeout, lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: point}}}
	peer.inspect = func(in extmerchantsettlement.SettlementCommand) {
		var state string
		var commandState string
		require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT status FROM merchant_settlement_installments WHERE id=$1", claimed[0].ID.UUID()).Scan(&state))
		require.Equal(t, "sent", state, "installment must be durably sent before network I/O")
		require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT status FROM financial_command_executions WHERE command_id=$1", in.RequestID).Scan(&commandState))
		require.Equal(t, "dispatching", commandState)
		require.Equal(t, payoutJournalForInstallment(claimed[0].ID).CommandID, in.RequestID)
		require.Equal(t, int64(claimed[0].AmountMinor), in.AmountMinor)
		require.Equal(t, destination, in.Destination)
		require.Equal(t, merchant, in.MerchantID)
		require.Equal(t, contract.ID.String(), in.SourceID)
		require.Equal(t, point, in.Position)
	}
	worker, err := NewSettlementLifecycle(f.pool, receipts, executions, f.clock, peer, "confirmed-payout-provider")
	require.NoError(t, err)
	var result ProcessResult
	dispatchErr := uc.dispatchSharedClaim(f.ctx, worker, claimed[0], &result)
	expectedCalls := 1
	if timeout {
		require.ErrorIs(t, dispatchErr, context.DeadlineExceeded)
		require.Len(t, peer.requests, 1)
		before := f.installments(t, contract.ID)[0]
		require.Nil(t, before.FinancialSettlementInstructionID)
		require.Equal(t, model.SentMerchantSettlementInstallmentStatus, before.Status)
		f.clock.Set(f.clock.Now().Add(10 * time.Minute))
		var leased []model.MerchantSettlementInstallment
		require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var err error
				leased, err = uc.installment.Tx(tx).ClaimReconciliation(ctx, f.clock.Now(), time.Minute, 10)
				return err
			})
		}))
		require.Len(t, leased, 1)
		peer.lookupErr = context.DeadlineExceeded // recovery must never re-resolve the Position
		worker, err = NewSettlementLifecycle(f.pool, receipts, executions, f.clock, peer, "new-configured-provider")
		require.NoError(t, err)
		require.NoError(t, uc.recoverSharedDispatch(f.ctx, worker, leased[0], &result))
		expectedCalls = 2
		require.Equal(t, peer.requests[0], peer.requests[1])
		require.Len(t, peer.lookupCalls, 1)
	} else {
		require.NoError(t, dispatchErr)
	}
	require.Equal(t, 1, result.Sent)
	require.Len(t, peer.requests, expectedCalls)
	actual := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, actual.Status)
	require.NotNil(t, actual.FinancialSettlementInstructionID)
	require.Equal(t, fakePayoutAcceptance(peer.requests[0].RequestID).PayoutID, *actual.FinancialSettlementInstructionID)
	require.Nil(t, actual.SucceededAt)
	require.Empty(t, peer.positionCalls)
	// The actual financial command was accepted, not paid; another stale
	// claim cannot send it again or create another foreign request ID.
	require.Error(t, uc.dispatchSharedClaim(f.ctx, worker, claimed[0], &result))
	require.Len(t, peer.requests, expectedCalls)
	// Exact allocation and payout identities are durably persisted. Polling
	// the accepted payout cannot send another RequestSettlement.
	require.NotNil(t, actual.FinancialSettlementAllocationID)
	acceptance := fakePayoutAcceptance(peer.requests[0].RequestID)
	require.Equal(t, acceptance.AllocationID, *actual.FinancialSettlementAllocationID)
	observed := func(state extmerchantsettlement.PayoutStatus, at time.Time) {
		peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(acceptance.PayoutID), AllocationID: uuid.MustParse(acceptance.AllocationID), Status: state, ChangedAt: &at}
		if at.After(f.clock.Now()) {
			f.clock.Set(at)
		}
		row := f.installments(t, contract.ID)[0]
		require.NoError(t, uc.reconcileSharedPayout(f.ctx, worker, row, &result))
	}
	start := f.clock.Now()
	observed(extmerchantsettlement.PayoutProcessing, start)
	observed(extmerchantsettlement.PayoutUnknown, start.Add(time.Minute))
	paidAt := start.Add(2*time.Minute + 123*time.Nanosecond)
	observed(extmerchantsettlement.PayoutSucceeded, paidAt)
	require.Equal(t, 1, result.Succeeded)
	paid := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, paid.Status)
	require.NotNil(t, paid.SucceededAt)
	require.NotNil(t, paid.NextReconcileAt)
	require.True(t, paid.NextReconcileAt.After(f.clock.Now().Add(time.Hour)))
	var actualEvidence extmerchantsettlement.PayoutStatusObservation
	require.NoError(t, json.Unmarshal(paid.PayoutStatusEvidence, &actualEvidence))
	require.Equal(t, paidAt, *actualEvidence.ChangedAt, "FC nanosecond precision must survive PostgreSQL")
	observed(extmerchantsettlement.PayoutSucceeded, paidAt)
	observed(extmerchantsettlement.PayoutProcessing, start)
	require.Equal(t, 1, result.Succeeded)
	// Run the actual scheduled reversal review when the successful payout
	// becomes due again, not a financial replacement command.
	reversedAt := paid.NextReconcileAt.Add(time.Second)
	f.clock.Set(reversedAt)
	peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(acceptance.PayoutID), AllocationID: uuid.MustParse(acceptance.AllocationID), Status: extmerchantsettlement.PayoutReversed, ChangedAt: &reversedAt}
	review, err := uc.ProcessSharedDue(f.ctx, worker)
	require.NoError(t, err)
	require.Zero(t, review.Claimed)
	reversed := f.installments(t, contract.ID)[0]
	require.Equal(t, paid.SucceededAt, reversed.SucceededAt, "reversal must not erase the historical success")
	require.Nil(t, reversed.NextReconcileAt)
	require.NoError(t, json.Unmarshal(reversed.PayoutStatusEvidence, &actualEvidence))
	require.Equal(t, extmerchantsettlement.PayoutReversed, actualEvidence.Status)
	require.Equal(t, reversedAt, *actualEvidence.ChangedAt)
	var history []payoutHistoryEntry
	require.NoError(t, json.Unmarshal(reversed.PayoutStatusHistory, &history))
	require.Len(t, history, 6)
	require.Len(t, peer.requests, expectedCalls)
	require.Equal(t, 6, peer.statusReads)
	// Exercise the actual scheduled entry point for the remaining tranche.
	second := f.installments(t, contract.ID)[1]
	f.clock.Set(second.DueAt.Add(time.Hour))
	peer.lookupErr = nil
	peer.inspect = func(in extmerchantsettlement.SettlementCommand) {
		require.Equal(t, payoutJournalForInstallment(second.ID).CommandID, in.RequestID)
		require.Equal(t, int64(second.AmountMinor), in.AmountMinor)
		secondAcceptance := fakePayoutAcceptance(in.RequestID)
		at := f.clock.Now()
		peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(secondAcceptance.PayoutID), AllocationID: uuid.MustParse(secondAcceptance.AllocationID), Status: extmerchantsettlement.PayoutRequested, ChangedAt: &at}
	}
	got, err := uc.ProcessSharedDue(f.ctx, worker)
	require.NoError(t, err)
	require.Equal(t, 1, got.Claimed)
	require.Equal(t, 1, got.Sent)
	require.Len(t, peer.requests, expectedCalls+1)
	require.Equal(t, 7, peer.statusReads, "only the newly accepted payout is polled; reversal is not redispatched")
}
