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

type retryBudgetPeer struct {
	pointTestPeer
	sendErr     error
	observation extmerchantsettlement.PayoutStatusObservation
	statusReads int
}

func (p *retryBudgetPeer) RequestSettlement(_ context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.requests = append(p.requests, in)
	if p.sendErr != nil {
		return extmerchantsettlement.SettlementAcceptance{}, p.sendErr
	}
	accepted := fakePayoutAcceptance(in.RequestID)
	p.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutRequested}
	return accepted, nil
}

func (p *retryBudgetPeer) GetSettlementPayoutStatus(_ context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	p.statusReads++
	if id != p.observation.PayoutID {
		return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
	}
	return p.observation, nil
}

func budgetWorkerFixture(t *testing.T, peer *retryBudgetPeer) (*pgSettlementFixture, *UseCase, *SettlementLifecycle, model.ContractID) {
	t.Helper()
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "budget-worker", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	plan := f.plan(t, contract.ID)
	rows := f.installments(t, contract.ID)
	f.clock.Set(rows[0].DueAt.Add(time.Minute))
	var merchant model.ExternalMerchantID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT external_merchant_id FROM merchant_profiles WHERE id=$1", f.merchant).Scan(&merchant))
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: f.clock.Now()}
	executions := financialcommandexecutionrp.New()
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
	worker, err := NewSettlementLifecycle(f.pool, commandreceiptrp.New(), executions, f.clock, peer, "confirmed-payout-provider")
	require.NoError(t, err)
	return f, uc, worker, contract.ID
}

func TestSharedWorkerWriteBudgetAndLateAcceptancePostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{sendErr: context.DeadlineExceeded, pointTestPeer: pointTestPeer{
		lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}},
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	for i := 1; i <= 8; i++ {
		_, err := uc.ProcessDue(f.ctx, worker)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Len(t, peer.requests, i)
		row := f.installments(t, contractID)[0]
		require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
		require.Nil(t, row.FinancialSettlementInstructionID)
		require.NotNil(t, row.NextReconcileAt)
		f.clock.Set(row.NextReconcileAt.Add(time.Second))
	}
	row := f.installments(t, contractID)[0]
	// The production worker must not spend further attempts after restart.
	for i := 0; i < 3; i++ {
		worker, err := NewSettlementLifecycle(f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New(), f.clock, peer, "confirmed-payout-provider")
		require.NoError(t, err)
		_, err = uc.ProcessDue(f.ctx, worker)
		require.NoError(t, err)
		require.Len(t, peer.requests, 8)
		row = f.installments(t, contractID)[0]
		require.NotNil(t, row.NextReconcileAt)
		f.clock.Set(row.NextReconcileAt.Add(time.Second))
	}
	require.NotNil(t, row.LastErrorCode)
	require.Contains(t, *row.LastErrorCode, "manual_review")
	for i := 1; i < len(peer.requests); i++ {
		require.Equal(t, peer.requests[0], peer.requests[i])
	}
	// A generation-authenticated late FC success is still accepted. Simulate
	// delivery after the process that sent attempt 8 lost its response; no live
	// RPC or unjournaled financial identity is involved.
	executions := financialcommandexecutionrp.New()
	requestID := peer.requests[0].RequestID
	accepted := fakePayoutAcceptance(requestID)
	result, err := json.Marshal(accepted)
	require.NoError(t, err)
	facts, err := json.Marshal(settlementAcceptanceEvidence(accepted))
	require.NoError(t, err)
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			execution, err := executions.Lock(ctx, tx, requestID)
			if err != nil {
				return err
			}
			require.Equal(t, repo.FinancialCommandUnresolved, execution.Status)
			var tokens map[string]uuid.UUID
			require.NoError(t, json.Unmarshal(execution.DispatchTokens, &tokens))
			require.Len(t, tokens, 8)
			conflict, err := executions.ReconcileAuthoritativeResult(ctx, tx, repo.FinancialCommandObservation{
				CommandID: requestID, Operation: execution.Operation, Fingerprint: execution.Fingerprint,
				Generation: 8, LeaseToken: tokens["8"], Result: result, Evidence: facts,
			}, f.clock.Now())
			require.False(t, conflict)
			return err
		})
	}))
	at := f.clock.Now()
	peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutProcessing, ChangedAt: &at}
	_, err = uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	row = f.installments(t, contractID)[0]
	require.Equal(t, &accepted.PayoutID, row.FinancialSettlementInstructionID)
	require.Nil(t, row.LastErrorCode, "late compatible ACK resolves budget review without erasing any financial conflict")
	require.Len(t, peer.requests, 8)
	// Read-only payout verification is independent of the write budget.
	for i := 0; i < 10; i++ {
		f.clock.Set(row.NextReconcileAt.Add(time.Second))
		at := f.clock.Now()
		peer.observation.ChangedAt = &at
		if i%2 == 0 {
			peer.observation.Status = extmerchantsettlement.PayoutUnknown
		} else {
			peer.observation.Status = extmerchantsettlement.PayoutProcessing
		}
		_, err = uc.ProcessDue(f.ctx, worker)
		require.NoError(t, err)
		row = f.installments(t, contractID)[0]
	}
	require.Equal(t, 10, peer.statusReads)
	require.Len(t, peer.requests, 8)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	f.clock.Set(row.NextReconcileAt.Add(time.Second))
	paidAt := f.clock.Now()
	peer.observation.Status = extmerchantsettlement.PayoutSucceeded
	peer.observation.ChangedAt = &paidAt
	_, err = uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	row = f.installments(t, contractID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, row.Status)
	for range 9 {
		f.clock.Set(row.NextReconcileAt.Add(time.Second))
		_, err = uc.ProcessDue(f.ctx, worker)
		require.NoError(t, err)
		row = f.installments(t, contractID)[0]
		require.Nil(t, row.LastErrorCode)
	}
	require.Equal(t, 20, peer.statusReads)
	require.Len(t, peer.requests, 8)
	f.clock.Set(row.NextReconcileAt.Add(time.Second))
	reversedAt := f.clock.Now()
	peer.observation.Status = extmerchantsettlement.PayoutReversed
	peer.observation.ChangedAt = &reversedAt
	_, err = uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	row = f.installments(t, contractID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, row.Status)
	require.Nil(t, row.NextReconcileAt)
	require.Equal(t, "reversed", CurrentInstallmentPayout(row).Status)
	require.Len(t, peer.requests, 8)
}

func TestSharedWorkerPermanentPreDispatchReviewPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{pointTestPeer: pointTestPeer{
		lookupErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil),
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	got, err := uc.ProcessDue(f.ctx, worker)
	require.Error(t, err)
	require.Equal(t, 1, got.ManualReview)
	row := f.installments(t, contractID)[0]
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
	require.Nil(t, row.ClaimOwner)
	require.NotNil(t, row.LastErrorCode)
	require.Contains(t, *row.LastErrorCode, "manual_review")
	require.Empty(t, peer.requests)
	f.clock.Set(f.clock.Now().Add(time.Hour))
	got, err = uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	require.Zero(t, got.Claimed)
	require.Len(t, peer.lookupCalls, 1)
	require.Empty(t, peer.requests)
}

func TestSharedWorkerActivationWriteBudgetPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{pointTestPeer: pointTestPeer{
		activateErr: context.DeadlineExceeded,
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	for i := 1; i <= 8; i++ {
		_, err := uc.ProcessDue(f.ctx, worker)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Len(t, peer.positionCalls, i)
		require.Empty(t, peer.requests)
		row := f.installments(t, contractID)[0]
		if i < 8 {
			require.NotNil(t, row.NextDispatchAt)
			f.clock.Set(*row.NextDispatchAt)
		}
	}
	row := f.installments(t, contractID)[0]
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, "manual_review_retry_budget_exhausted", derefString(row.LastErrorCode))
	require.Nil(t, row.ClaimOwner)
	store := financialcommandexecutionrp.New()
	worker, err := NewSettlementLifecycle(f.pool, commandreceiptrp.New(), store, f.clock, peer, "confirmed-payout-provider")
	require.NoError(t, err)
	for range 3 {
		got, err := uc.ProcessDue(f.ctx, worker)
		require.NoError(t, err)
		require.Zero(t, got.Claimed)
	}
	for i := 1; i < len(peer.positionCalls); i++ {
		require.Equal(t, peer.positionCalls[0], peer.positionCalls[i])
	}
	require.Len(t, peer.positionCalls, 8)
	require.Len(t, peer.lookupCalls, 8)
	require.Empty(t, peer.requests)
}

func TestSharedWorkerPermanentPostDispatchReviewPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{sendErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil), pointTestPeer: pointTestPeer{
		lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}},
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	got, err := uc.ProcessDue(f.ctx, worker)
	require.Error(t, err)
	require.Equal(t, 1, got.ManualReview)
	row := f.installments(t, contractID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, "manual_review_permanent_failed_precondition", derefString(row.LastErrorCode))
	require.Nil(t, row.FinancialSettlementInstructionID)
	require.Len(t, peer.requests, 1)
	for range 3 {
		f.clock.Set(row.NextReconcileAt.Add(time.Second))
		got, err = uc.ProcessDue(f.ctx, worker)
		require.NoError(t, err)
		require.Zero(t, got.ManualReview, "already persisted review isn't a new update")
		row = f.installments(t, contractID)[0]
	}
	require.Len(t, peer.requests, 1)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
}

func TestSharedWorkerTransientPreDispatchDoesNotConsumeBudgetPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{pointTestPeer: pointTestPeer{
		lookupErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassTransient, nil),
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	for i := 1; i <= 10; i++ {
		got, err := uc.ProcessDue(f.ctx, worker)
		require.Error(t, err)
		require.Zero(t, got.ManualReview)
		row := f.installments(t, contractID)[0]
		require.Equal(t, "pre_dispatch_retry_transient", derefString(row.LastErrorCode))
		require.EqualValues(t, i, row.PreDispatchAttemptCount)
		require.NotNil(t, row.NextDispatchAt)
		require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
		f.clock.Set(*row.NextDispatchAt)
	}
	require.Len(t, peer.lookupCalls, 10)
	require.Empty(t, peer.positionCalls)
	require.Empty(t, peer.requests)
	peer.lookupErr = nil
	peer.lookupResult = extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}}
	got, err := uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	require.Equal(t, 1, got.Sent)
	require.Len(t, peer.requests, 1)
}

func TestSharedWorkerStaleReviewCASPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{}
	f, uc, _, contractID := budgetWorkerFixture(t, peer)
	first, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, first, 1)
	f.clock.Set(first[0].ClaimUntil.Add(time.Second))
	second, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, second, 1)
	var result ProcessResult
	require.NoError(t, uc.flagPermanentPayoutReview(f.ctx, first[0], extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil), &result))
	require.Zero(t, result.ManualReview)
	row := f.installments(t, contractID)[0]
	require.Equal(t, second[0].ClaimGeneration, row.ClaimGeneration)
	require.Nil(t, row.LastErrorCode)
}

func TestSharedWorkerReviewDoesNotStarveOtherDueSharesPostgreSQL(t *testing.T) {
	peer := &retryBudgetPeer{pointTestPeer: pointTestPeer{
		lookupErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil),
	}}
	f, uc, worker, contractID := budgetWorkerFixture(t, peer)
	_, err := uc.ProcessDue(f.ctx, worker)
	require.Error(t, err)
	rows := f.installments(t, contractID)
	require.NotNil(t, rows[0].LastErrorCode)
	require.GreaterOrEqual(t, len(rows), 2)
	peer.lookupErr = nil
	peer.lookupResult = extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive,
		Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}}
	f.clock.Set(rows[1].DueAt.Add(time.Second))
	got, err := uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	require.Equal(t, 1, got.Claimed)
	require.Equal(t, 1, got.Sent)
	require.Len(t, peer.requests, 1)
	require.Equal(t, payoutJournalForInstallment(rows[1].ID).CommandID, peer.requests[0].RequestID)
	after := f.installments(t, contractID)
	require.Equal(t, rows[0].LastErrorCode, after[0].LastErrorCode)
}
