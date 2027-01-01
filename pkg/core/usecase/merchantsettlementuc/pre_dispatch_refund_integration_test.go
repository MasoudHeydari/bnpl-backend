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
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestSharedRefundRecoversExpiredUndispatchedClaimPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "crashed", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	before := f.installments(t, contract.ID)[0]
	f.clock.Set(before.DueAt.Add(time.Hour))
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	var merchant model.ExternalMerchantID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT external_merchant_id FROM merchant_profiles WHERE id=$1", f.merchant).Scan(&merchant))
	event := model.AuthoritativeMerchantRefund{
		EventID: "pre-dispatch-refund-event", RefundID: "pre-dispatch-refund", ContractID: contract.ID, Revision: 1,
		Currency: contract.Currency, ExternalMerchantID: merchant, FinancialRefundRef: "fc-pre-dispatch-refund",
		RemainingGrossAmountMinor: 80_000_000, OccurredAt: f.clock.Now(), ReasonCode: "return", CorrelationID: "pre-dispatch-refund",
	}
	require.NoError(t, uc.AcceptAuthoritativeRefund(f.ctx, event))
	f.clock.Set(claimed[0].ClaimUntil.Add(time.Second))
	restarted := f.useCase(t, "restarted", f.client)
	rows, err := restarted.claimDue(f.ctx)
	require.NoError(t, err)
	require.Empty(t, rows, "unapplied refund must prevent reclaim of an expired claim")
	require.NoError(t, restarted.ProcessAuthoritativeRefunds(f.ctx))
	after := f.installments(t, contract.ID)[0]
	require.Equal(t, before.ID, after.ID)
	require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, after.Status)
	require.EqualValues(t, 77_600_000, after.AmountMinor)
	require.Equal(t, claimed[0].ClaimGeneration, after.ClaimGeneration)
	require.Nil(t, after.ClaimOwner)
	require.Empty(t, f.client.executeKeys())
}

// refundClaimPeer lets the test commit the refund on another connection
// while the worker is in a real read-only FC preflight or a committed send.
type refundClaimPeer struct {
	pointTestPeer
	observedAt   time.Time
	beforeLookup func(model.ExternalMerchantEntitlementID)
	beforeSend   func(extmerchantsettlement.SettlementCommand)
}

func (p *refundClaimPeer) LookupSettlementPosition(ctx context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	if p.beforeLookup != nil {
		p.beforeLookup(id)
	}

	return p.pointTestPeer.LookupSettlementPosition(ctx, id)
}

func (p *refundClaimPeer) RequestSettlement(ctx context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	if p.beforeSend != nil {
		p.beforeSend(in)
	}

	return p.pointTestPeer.RequestSettlement(ctx, in)
}

func (p *refundClaimPeer) GetSettlementPayoutStatus(_ context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	for _, request := range p.requests {
		accepted := fakePayoutAcceptance(request.RequestID)
		if accepted.PayoutID == id.String() {
			return extmerchantsettlement.PayoutStatusObservation{
				PayoutID: id, AllocationID: uuid.MustParse(accepted.AllocationID),
				Status: extmerchantsettlement.PayoutRequested, ChangedAt: &p.observedAt,
			}, nil
		}
	}

	return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
}

func seedRefundWorkerEntitlement(t *testing.T, f *pgSettlementFixture, contract model.Contract) model.ExternalMerchantID {
	t.Helper()
	plan := f.plan(t, contract.ID)
	var merchant model.ExternalMerchantID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT external_merchant_id FROM merchant_profiles WHERE id=$1", f.merchant).Scan(&merchant))
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: f.clock.Now()}
	version := int64(1)
	input := extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: contract.ID.String(), SourceVersion: &version,
		ExternalMerchantID: merchant.String(), Currency: string(plan.Currency), SettlementDestination: &destination,
		MerchantPayableAmountMinor: int64(plan.GrossPurchaseAmountMinor), MerchantTransactionFeeAmountMinor: int64(plan.CommissionAmountMinor),
	}
	_, err := commandreceipt.RunExclusive(
		f.ctx,
		f.pool,
		financialcommandexecutionrp.New(),
		commandreceipt.ExecutionRequest{
			CommandID: commandreceipt.MerchantEntitlementCommandID(contract.ID), Operation: commandreceipt.MerchantEntitlementOperation,
			Clock: f.clock, Intent: input,
		},
		func(context.Context) (commandreceipt.MerchantEntitlementEvidence, error) {
			return commandreceipt.MerchantEntitlementEvidence{
				MerchantEntitlementID: *contract.FinancialMerchantEntitlementID, RecognizedAt: f.clock.Now(),
			}, nil
		},
	)
	require.NoError(t, err)
	return merchant
}

func preDispatchRefundEvent(f *pgSettlementFixture, contract model.Contract, merchant model.ExternalMerchantID, revision int, amount uint64) model.AuthoritativeMerchantRefund {
	id := uuid.NewString()
	return model.AuthoritativeMerchantRefund{
		EventID: id, RefundID: "refund-" + id, ContractID: contract.ID, Revision: int64(revision),
		Currency: contract.Currency, ExternalMerchantID: merchant, FinancialRefundRef: "fc-refund-" + id,
		RemainingGrossAmountMinor: amount, OccurredAt: f.clock.Now(), ReasonCode: "return", CorrelationID: id,
	}
}

func requireNoPayoutJournal(t *testing.T, f *pgSettlementFixture, id model.MerchantSettlementInstallmentID) {
	t.Helper()
	key := payoutJournalForInstallment(id)
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM financial_command_executions WHERE command_id=$1", key.CommandID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT count(*) FROM admin_command_receipts WHERE command_id IN ($1,$2,$3)",
		key.CommandID,
		key.ReceiptID,
		payoutBindingForInstallment(id),
	).Scan(&count))
	require.Zero(t, count)
}

func TestSharedRefundBeforeDispatchReleasesClaimAndBatchAdvancesPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "settler", f.client)
	refundUC := f.useCase(t, "refund", f.client)
	contract := f.contract(t)
	other := f.contract(t)
	f.activate(t, uc, contract)
	f.activate(t, uc, other)
	before := f.installments(t, contract.ID)[0]
	f.clock.Set(before.DueAt.Add(time.Hour))
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	seedRefundWorkerEntitlement(t, f, other)
	refund := preDispatchRefundEvent(f, contract, merchant, 1, 80_000_000)
	entered, resumed := make(chan struct{}), make(chan struct{})
	peer := &refundClaimPeer{
		observedAt: f.clock.Now(),
		pointTestPeer: pointTestPeer{
			lookupResult: extmerchantsettlement.PositionLookupResult{
				Outcome:  extmerchantsettlement.PositionLookupActive,
				Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
			},
		},
		beforeLookup: func(id model.ExternalMerchantEntitlementID) {
			if id == *contract.FinancialMerchantEntitlementID {
				close(entered)
				<-resumed
			}
		},
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	type completed struct {
		result ProcessResult
		err    error
	}
	done := make(chan completed, 1)
	go func() {
		result, err := uc.ProcessDue(f.ctx, w)
		done <- completed{result, err}
	}()
	<-entered
	// Worker has claimed but not committed BindDispatch. The real inbox
	// transaction commits while the external read is blocked.
	err = refundUC.AcceptAuthoritativeRefund(f.ctx, refund)
	close(resumed)
	require.NoError(t, err)
	result := <-done
	require.Error(t, result.err)
	require.Equal(t, 2, result.result.Claimed)
	require.Equal(t, 1, result.result.Released)
	require.Equal(t, 1, result.result.Sent)
	require.Len(t, peer.requests, 1)
	require.Equal(t, other.ID.String(), peer.requests[0].SourceID)
	released := f.installments(t, contract.ID)[0]
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, released.Status)
	require.Equal(t, before.AmountMinor, released.AmountMinor)
	require.EqualValues(t, 1, released.ClaimGeneration)
	requireNoPayoutJournal(t, f, before.ID)

	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	require.NoError(t, refundUC.AcceptAuthoritativeRefund(f.ctx, refund)) // exact duplicate
	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	adjusted := f.installments(t, contract.ID)[0]
	require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, adjusted.Status)
	require.EqualValues(t, 77_600_000, adjusted.AmountMinor)
	require.Equal(t, before.ID, adjusted.ID)

	// A second lease of the same adjusted installment fails before dispatch
	// and restores its exact adjusted status/amount, not pending.
	peer.beforeLookup = nil
	peer.lookupErr = context.DeadlineExceeded
	result2, err := uc.ProcessDue(f.ctx, w)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, result2.Released)
	again := f.installments(t, contract.ID)[0]
	require.Equal(t, adjusted.Status, again.Status)
	require.Equal(t, adjusted.AmountMinor, again.AmountMinor)
	require.EqualValues(t, 2, again.ClaimGeneration)
	requireNoPayoutJournal(t, f, before.ID)
	peer.lookupErr = nil

	second := preDispatchRefundEvent(f, contract, merchant, 2, 60_000_000)
	require.NoError(t, refundUC.AcceptAuthoritativeRefund(f.ctx, second))
	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	deferred := f.installments(t, contract.ID)[0]
	require.NotNil(t, deferred.NextDispatchAt)
	require.Equal(t, again.NextDispatchAt, deferred.NextDispatchAt)
	require.EqualValues(t, 1, deferred.PreDispatchAttemptCount)
	require.Equal(t, before.DueAt, deferred.DueAt)
	next, err := uc.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Zero(t, next.Claimed)
	f.clock.Set(*deferred.NextDispatchAt)
	next, err = uc.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Equal(t, 1, next.Sent)
	require.Len(t, peer.requests, 2)
	require.EqualValues(t, 58_200_000, peer.requests[1].AmountMinor)
	require.Equal(t, payoutJournalForInstallment(before.ID).CommandID, peer.requests[1].RequestID)
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, before.ID, row.ID)
	require.EqualValues(t, 3, row.ClaimGeneration)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.NotNil(t, row.FinancialSettlementInstructionID)
}

func TestSharedRefundAfterCommittedDispatchRetainsJournalPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker", f.client)
	refundUC := f.useCase(t, "refund", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	original := f.installments(t, contract.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	event := preDispatchRefundEvent(f, contract, merchant, 1, 80_000_000)
	peer := &refundClaimPeer{observedAt: f.clock.Now(), pointTestPeer: pointTestPeer{
		failFirst: true,
		lookupResult: extmerchantsettlement.PositionLookupResult{
			Outcome:  extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
		},
	}}
	entered, resumed := make(chan struct{}), make(chan struct{})
	peer.beforeSend = func(extmerchantsettlement.SettlementCommand) {
		close(entered)
		<-resumed
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	var result ProcessResult
	done := make(chan error, 1)
	go func() { done <- uc.dispatchSharedClaim(f.ctx, w, claimed[0], &result) }()
	<-entered
	// MarkSent + command and journal already committed before the fake RPC.
	err = refundUC.AcceptAuthoritativeRefund(f.ctx, event)
	close(resumed)
	require.NoError(t, err)
	require.ErrorIs(t, <-done, context.DeadlineExceeded)
	require.Zero(t, result.Released)
	require.Len(t, peer.requests, 1)
	require.EqualValues(t, original.AmountMinor, peer.requests[0].AmountMinor)
	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, claimed[0].ClaimGeneration, row.ClaimGeneration)
	require.Equal(t, original.AmountMinor, row.AmountMinor)
	require.NotNil(t, row.DispatchMerchantID)
	var journalCount int
	key := payoutJournalForInstallment(row.ID)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM admin_command_receipts WHERE command_id IN ($1,$2)", key.CommandID, payoutBindingForInstallment(row.ID)).Scan(&journalCount))
	require.Equal(t, 2, journalCount)
	var unapplied int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_settlement_refund_inbox WHERE event_id=$1 AND applied_at IS NULL", event.EventID).Scan(&unapplied))
	require.Equal(t, 1, unapplied)
}

func TestSharedRefundFullAfterCrashedAdjustedClaimPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "crashed", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	original := f.installments(t, contract.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	first := preDispatchRefundEvent(f, contract, merchant, 1, 80_000_000)
	require.NoError(t, uc.AcceptAuthoritativeRefund(f.ctx, first))
	require.NoError(t, uc.ProcessAuthoritativeRefunds(f.ctx))
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.EqualValues(t, 77_600_000, claimed[0].AmountMinor)
	require.NotNil(t, claimed[0].ClaimOriginStatus)
	require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, *claimed[0].ClaimOriginStatus)
	final := preDispatchRefundEvent(f, contract, merchant, 2, 0)
	require.NoError(t, uc.AcceptAuthoritativeRefund(f.ctx, final))
	f.clock.Set(claimed[0].ClaimUntil.Add(time.Second))
	restarted := f.useCase(t, "restarted", f.client)
	require.NoError(t, restarted.ProcessAuthoritativeRefunds(f.ctx))
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, original.ID, row.ID)
	require.EqualValues(t, claimed[0].AmountMinor, row.AmountMinor, "commercial cancellation must preserve prior adjusted amount history")
	require.Equal(t, claimed[0].ClaimGeneration, row.ClaimGeneration)
	require.NoError(t, uc.releaseClaim(f.ctx, claimed[0]))
	rows, err := restarted.claimDue(f.ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	requireNoPayoutJournal(t, f, original.ID)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, f.plan(t, contract.ID).Status)
}

func TestSharedCancellationRecoversExpiredUndispatchedClaimPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "crashed", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	original := f.installments(t, contract.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.ErrorIs(t, startRecoveryTestCancellation(t, f, uc, contract.ID), ErrSettlementInFlight)
	f.clock.Set(claimed[0].ClaimUntil.Add(time.Second))
	restarted := f.useCase(t, "restarted", f.client)
	require.NoError(t, startRecoveryTestCancellation(t, f, restarted, contract.ID))
	restored := f.installments(t, contract.ID)[0]
	require.Equal(t, original.ID, restored.ID)
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, restored.Status)
	require.Nil(t, restored.ClaimOwner)
	require.Equal(t, claimed[0].ClaimGeneration, restored.ClaimGeneration)
	// Saga cancellation now fences every due selection, including its
	// formerly claimed installment, and preserves the original schedule.
	rows, err := restarted.claimDue(f.ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	var outcome CancelOutcome
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			cq := restarted.contract.Tx(tx)
			_, err := cq.LockByID(ctx, contract.ID)
			if err != nil {
				return err
			}

			outcome, err = restarted.CancelForContractTx(ctx, tx, contract.ID)
			return err
		})
	}))
	require.False(t, outcome.Blocked)
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, f.installments(t, contract.ID)[0].Status)
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, f.plan(t, contract.ID).Status)
	requireNoPayoutJournal(t, f, original.ID)
}

type refundBeforeMarkSentExecutions struct {
	repo.FinancialCommandExecutions
	target  uuid.UUID
	claimed chan struct{}
	resume  chan struct{}
}

func (s refundBeforeMarkSentExecutions) Claim(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	token uuid.UUID,
	now time.Time,
	lease time.Duration,
) (repo.FinancialCommandExecution, bool, error) {
	row, owned, err := s.FinancialCommandExecutions.Claim(ctx, tx, id, token, now, lease)
	if err == nil && owned && id == s.target {
		close(s.claimed)
		<-s.resume
	}

	return row, owned, err
}

func TestSharedRefundBeforeMarkSentRollsBackExecutionPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "settler", f.client)
	refundUC := f.useCase(t, "refund", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	original := f.installments(t, contract.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	event := preDispatchRefundEvent(f, contract, merchant, 1, 80_000_000)
	peer := &refundClaimPeer{observedAt: f.clock.Now(), pointTestPeer: pointTestPeer{
		lookupResult: extmerchantsettlement.PositionLookupResult{
			Outcome:  extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
		},
	}}
	barrier := refundBeforeMarkSentExecutions{
		FinancialCommandExecutions: financialcommandexecutionrp.New(),
		target:                     payoutJournalForInstallment(original.ID).CommandID,
		claimed:                    make(chan struct{}), resume: make(chan struct{}),
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		barrier,
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	var result ProcessResult
	done := make(chan error, 1)
	go func() { done <- uc.dispatchSharedClaim(f.ctx, w, claimed[0], &result) }()
	<-barrier.claimed
	// Financial execution's Claim exists only inside this uncommitted
	// transaction. The refund holds a different physical connection and can
	// commit before BindDispatch takes the Plan/Installment locks.
	err = refundUC.AcceptAuthoritativeRefund(f.ctx, event)
	close(barrier.resume)
	require.NoError(t, err)
	require.Error(t, <-done)
	require.Equal(t, 1, result.Released)
	require.Empty(t, peer.requests)
	requireNoPayoutJournal(t, f, original.ID)
	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, row.Status)
	require.EqualValues(t, 77_600_000, row.AmountMinor)
	require.Equal(t, original.ID, row.ID)
}
