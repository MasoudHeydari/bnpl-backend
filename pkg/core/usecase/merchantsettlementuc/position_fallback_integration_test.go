//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type fallbackLookupReply struct {
	result extmerchantsettlement.PositionLookupResult
	err    error
}

type fallbackPositionPeer struct {
	refundClaimPeer
	replies         []fallbackLookupReply
	beforeReply     func(int)
	afterActivation func()
}

func (p *fallbackPositionPeer) LookupSettlementPosition(_ context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	p.lookupCalls = append(p.lookupCalls, id)
	if p.beforeReply != nil {
		p.beforeReply(len(p.lookupCalls))
	}

	if len(p.replies) == 0 {
		return extmerchantsettlement.PositionLookupResult{}, errors.New("unexpected lookup")
	}

	reply := p.replies[0]
	p.replies = p.replies[1:]
	return reply.result, reply.err
}

func (p *fallbackPositionPeer) ActivateNewPosition(ctx context.Context, in extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	out, err := p.pointTestPeer.ActivateNewPosition(ctx, in)
	if p.afterActivation != nil {
		p.afterActivation()
	}

	return out, err
}

func TestSharedFallbackLookupRetryPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "fallback-first", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	merchant := seedRefundWorkerEntitlement(t, f, contract)
	before := f.installments(t, contract.ID)[0]
	f.clock.Set(before.DueAt)
	winner := extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 3}
	rejection := extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, errors.New("FC activation rejected"))
	timeout := extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, context.DeadlineExceeded)
	peer := &fallbackPositionPeer{
		refundClaimPeer: refundClaimPeer{pointTestPeer: pointTestPeer{activateErr: rejection}, observedAt: f.clock.Now()},
		replies: []fallbackLookupReply{
			{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}},
			{err: timeout},
			{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: winner}},
		},
	}
	store := financialcommandexecutionrp.New()
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		store,
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	got, err := uc.ProcessDue(f.ctx, w)
	require.Error(t, err)
	row := f.installments(t, contract.ID)[0]
	intent := activationIntent(PositionLookupIntent{
		ContractID: contract.ID, MerchantID: merchant, EntitlementID: *contract.FinancialMerchantEntitlementID,
	})
	var executionStatus string
	var generation int64
	var tokens, input, rejectJSON []byte
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT status, generation, dispatch_tokens, immutable_input FROM financial_command_executions WHERE command_id=$1",
		intent.Journal.CommandID,
	).Scan(&executionStatus, &generation, &tokens, &input))
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT result FROM admin_command_receipts WHERE command_id=$1",
		positionRejectionID(intent.Journal.CommandID),
	).Scan(&rejectJSON))
	t.Logf(
		"first: status=%s reason=%s attempts=%d next=%v owner=%v generation=%d execution=%s execution_generation=%d tokens=%s rejection=%s lookups=%d activations=%d payouts=%d process=%+v err=%v",
		row.Status,
		derefString(row.LastErrorCode),
		row.PreDispatchAttemptCount,
		row.NextDispatchAt,
		row.ClaimOwner,
		row.ClaimGeneration,
		executionStatus,
		generation,
		tokens,
		rejectJSON,
		len(peer.lookupCalls),
		len(peer.positionCalls),
		len(peer.requests),
		got,
		err,
	)
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
	require.Nil(t, row.ClaimOwner)
	require.EqualValues(t, 1, row.ClaimGeneration)
	require.Equal(t, "pre_dispatch_retry_ambiguous", derefString(row.LastErrorCode))
	require.EqualValues(t, 1, row.PreDispatchAttemptCount)
	require.NotNil(t, row.NextDispatchAt)
	require.Equal(t, 1, got.Released)
	require.Zero(t, got.ManualReview)
	require.Len(t, peer.lookupCalls, 2)
	require.Equal(t, []extmerchantsettlement.NewPositionCommand{intent.Command}, peer.positionCalls)
	require.Empty(t, peer.requests)
	requireNoPayoutJournal(t, f, row.ID)
	var storedRejection positionActivationRejection
	require.NoError(t, json.Unmarshal(rejectJSON, &storedRejection))
	require.Equal(t, extcheckoutpayment.FailureClassPermanentFailedPrecondition, storedRejection.Reason)
	var dispatchTokens map[string]uuid.UUID
	require.NoError(t, json.Unmarshal(tokens, &dispatchTokens))
	require.Len(t, dispatchTokens, 1)

	// A separate physical pool and new worker reconstruct state from PostgreSQL.
	otherPool, err := postgres.NewPool(f.ctx, f.pool.Pool.Config().Copy())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, otherPool.Close()) })
	restarted := f.useCase(t, "fallback-restarted", f.client)
	restarted.pool = otherPool
	w, err = NewSettlementLifecycle(
		otherPool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	f.clock.Set(row.NextDispatchAt.Add(-time.Microsecond))
	got, err = restarted.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Zero(t, got.Claimed)
	require.Len(t, peer.lookupCalls, 2)
	f.clock.Set(*row.NextDispatchAt)
	got, err = restarted.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Equal(t, 1, got.Sent)
	require.Zero(t, got.ManualReview)
	after := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, after.Status)
	require.Equal(t, before.AmountMinor, after.AmountMinor)
	require.Equal(t, before.DueAt, after.DueAt)
	require.EqualValues(t, 2, after.ClaimGeneration)
	require.Nil(t, after.NextDispatchAt)
	require.Nil(t, after.LastErrorCode)
	require.Len(t, peer.lookupCalls, 3)
	require.Len(t, peer.positionCalls, 1)
	require.Len(t, peer.requests, 1)
	request := peer.requests[0]
	require.Equal(t, winner, request.Position)
	require.Equal(t, merchant, request.MerchantID)
	require.Equal(t, contract.FinancialMerchantEntitlementID.String(), request.EntitlementID)
	require.EqualValues(t, before.AmountMinor, request.AmountMinor)
	require.Equal(t, payoutJournalForInstallment(before.ID).CommandID, request.RequestID)
	var entitlementInput []byte
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT immutable_input FROM financial_command_executions WHERE command_id=$1",
		commandreceipt.MerchantEntitlementCommandID(contract.ID),
	).Scan(&entitlementInput))
	var recognized extcheckoutpayment.RecordMerchantEntitlementInput
	require.NoError(t, json.Unmarshal(entitlementInput, &recognized))
	require.Equal(t, *recognized.SettlementDestination, request.Destination)
	var afterTokens, afterInput, afterRejection []byte
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT dispatch_tokens, immutable_input FROM financial_command_executions WHERE command_id=$1",
		intent.Journal.CommandID,
	).Scan(&afterTokens, &afterInput))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT result FROM admin_command_receipts WHERE command_id=$1", positionRejectionID(intent.Journal.CommandID)).Scan(&afterRejection))
	require.JSONEq(t, string(tokens), string(afterTokens))
	require.JSONEq(t, string(input), string(afterInput))
	require.JSONEq(t, string(rejectJSON), string(afterRejection))
	got, err = restarted.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Zero(t, got.Sent)
	require.Len(t, peer.requests, 1)
}

func TestSharedFallbackLookupOutcomesPostgreSQL(t *testing.T) {
	negative := fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}}
	winner := extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 4}
	active := fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: winner}}
	transient := func(message string) fallbackLookupReply {
		return fallbackLookupReply{err: cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassTransient, errors.New(message)))}
	}
	for _, tc := range []struct {
		name          string
		reply         fallbackLookupReply
		retry, review string
	}{
		{name: "active", reply: active},
		{name: "timeout", reply: fallbackLookupReply{err: context.DeadlineExceeded}, retry: "pre_dispatch_retry_dependency_timeout"},
		{name: "unavailable", reply: transient("FC unavailable"), retry: "pre_dispatch_retry_transient"},
		{name: "breaker_open", reply: transient("FC circuit open"), retry: "pre_dispatch_retry_transient"},
		{name: "resource_exhausted", reply: transient("FC resource exhausted"), retry: "pre_dispatch_retry_transient"},
		{name: "malformed", reply: fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive}}, retry: "pre_dispatch_retry_dependency_unavailable"},
		{name: "auth", reply: fallbackLookupReply{err: cerr.Forbidden(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentAuth, nil))}, review: "manual_review_permanent_auth"},
		{name: "ineligible", reply: fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupIneligible}}, review: "manual_review_permanent_failed_precondition"},
		{name: "still_negative", reply: negative, review: "manual_review_permanent_failed_precondition"},
		{name: "evidence_conflict", reply: fallbackLookupReply{err: cerr.Conflict(commandreceipt.ErrFinancialEvidenceConflict)}, review: repo.MerchantSettlementResultMismatch},
		{name: "idempotency_conflict", reply: fallbackLookupReply{err: cerr.IdempotencyConflict(nil)}, review: repo.MerchantSettlementResultMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "fallback-outcomes", f.client)
			contract := f.contract(t)
			f.activate(t, uc, contract)
			merchant := seedRefundWorkerEntitlement(t, f, contract)
			row := f.installments(t, contract.ID)[0]
			f.clock.Set(row.DueAt)
			peer := &fallbackPositionPeer{
				refundClaimPeer: refundClaimPeer{pointTestPeer: pointTestPeer{
					activateErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil),
				}, observedAt: f.clock.Now()},
				replies: []fallbackLookupReply{negative, tc.reply},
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
			got, err := uc.ProcessDue(f.ctx, w)
			require.Len(t, peer.positionCalls, 1)
			require.Len(t, peer.lookupCalls, 2)
			if tc.retry == "" && tc.review == "" {
				require.NoError(t, err)
				require.Equal(t, 1, got.Sent)
				require.Len(t, peer.requests, 1)
				require.Equal(t, winner, peer.requests[0].Position)
				return
			}

			require.Error(t, err)
			persisted := f.installments(t, contract.ID)[0]
			require.Nil(t, persisted.ClaimOwner)
			require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, persisted.Status)
			require.Equal(t, 1, got.Released)
			require.Empty(t, peer.requests)
			requireNoPayoutJournal(t, f, row.ID)
			if tc.review != "" {
				require.Equal(t, 1, got.ManualReview)
				require.Equal(t, tc.review, derefString(persisted.LastErrorCode))
				require.Nil(t, persisted.NextDispatchAt)
				require.Zero(t, persisted.PreDispatchAttemptCount)
				f.clock.Set(f.clock.Now().Add(time.Hour))
				got, err = uc.ProcessDue(f.ctx, w)
				require.NoError(t, err)
				require.Zero(t, got.Claimed)
				require.Len(t, peer.lookupCalls, 2)
				return
			}

			require.Zero(t, got.ManualReview)
			require.Equal(t, tc.retry, derefString(persisted.LastErrorCode))
			require.EqualValues(t, 1, persisted.PreDispatchAttemptCount)
			require.NotNil(t, persisted.NextDispatchAt)
			candidate := activationIntent(PositionLookupIntent{ContractID: contract.ID, MerchantID: merchant, EntitlementID: *contract.FinancialMerchantEntitlementID})
			var originalTokens []byte
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT dispatch_tokens FROM financial_command_executions WHERE command_id=$1", candidate.Journal.CommandID).Scan(&originalTokens))
			// A temporary failure after replaying the rejection must also defer.
			peer.replies = []fallbackLookupReply{negative, tc.reply, active}
			f.clock.Set(*persisted.NextDispatchAt)
			got, err = uc.ProcessDue(f.ctx, w)
			require.Error(t, err)
			require.Zero(t, got.ManualReview)
			persisted = f.installments(t, contract.ID)[0]
			require.EqualValues(t, 2, persisted.PreDispatchAttemptCount)
			require.NotNil(t, persisted.NextDispatchAt)
			require.Len(t, peer.positionCalls, 1)
			require.Len(t, peer.lookupCalls, 4)
			f.clock.Set(*persisted.NextDispatchAt)
			got, err = uc.ProcessDue(f.ctx, w)
			require.NoError(t, err)
			require.Equal(t, 1, got.Sent)
			require.Zero(t, got.ManualReview)
			require.Len(t, peer.requests, 1)
			require.Equal(t, winner, peer.requests[0].Position)
			require.Len(t, peer.positionCalls, 1)
			var currentTokens []byte
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT dispatch_tokens FROM financial_command_executions WHERE command_id=$1", candidate.Journal.CommandID).Scan(&currentTokens))
			require.JSONEq(t, string(originalTokens), string(currentTokens))
		})
	}
}

type fallbackRacePeer struct {
	mu                sync.Mutex
	lookups           map[model.ExternalMerchantEntitlementID]int
	activations       []extmerchantsettlement.NewPositionCommand
	requests          []extmerchantsettlement.SettlementCommand
	initialReads      chan struct{}
	winnerCommitted   chan struct{}
	winner            extmerchantsettlement.SettlementPosition
	winnerEntitlement string
}

func (p *fallbackRacePeer) LookupSettlementPosition(ctx context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	p.mu.Lock()
	p.lookups[id]++
	n := p.lookups[id]
	if n == 1 {
		if len(p.lookups) == 2 {
			close(p.initialReads)
		}

		p.mu.Unlock()
		select {
		case <-p.initialReads:
			return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}, nil

		case <-ctx.Done():
			return extmerchantsettlement.PositionLookupResult{}, ctx.Err()
		}
	}

	winner := p.winner
	if id.String() == p.winnerEntitlement && n == 2 {
		close(p.winnerCommitted) // activation's acceptance and binding already committed in BNPL
	}

	loserFallback := id.String() != p.winnerEntitlement && n == 2
	p.mu.Unlock()
	if loserFallback {
		return extmerchantsettlement.PositionLookupResult{}, context.DeadlineExceeded
	}

	return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: winner}, nil
}

func (p *fallbackRacePeer) ActivateNewPosition(ctx context.Context, in extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	p.mu.Lock()
	p.activations = append(p.activations, in)
	if p.winner.ID == uuid.Nil {
		p.winner = extmerchantsettlement.SettlementPosition{ID: in.PositionID, Version: 2}
		p.winnerEntitlement = in.EntitlementID
		out := p.winner
		p.mu.Unlock()
		return out, nil
	}

	p.mu.Unlock()
	select {
	case <-p.winnerCommitted:
		return extmerchantsettlement.SettlementPosition{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil)

	case <-ctx.Done():
		return extmerchantsettlement.SettlementPosition{}, ctx.Err()
	}
}

func (p *fallbackRacePeer) RequestSettlement(_ context.Context, cmd extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, cmd)
	return fakePayoutAcceptance(cmd.RequestID), nil
}

func (p *fallbackRacePeer) GetSettlementPayoutStatus(context.Context, uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
}

func TestSharedFallbackPositionRacePostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	one, two := f.useCase(t, "fallback-race-a", f.client), f.useCase(t, "fallback-race-b", f.client)
	one.settings.BatchSize = 1
	two.settings.BatchSize = 1
	one.settings.ReconcileDelay = 10 * time.Minute
	two.settings.ReconcileDelay = 10 * time.Minute
	otherPool, err := postgres.NewPool(f.ctx, f.pool.Pool.Config().Copy())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, otherPool.Close()) })
	two.pool = otherPool
	contracts := []model.Contract{f.contract(t), f.contract(t)}
	for _, contract := range contracts {
		f.activate(t, one, contract)
		seedRefundWorkerEntitlement(t, f, contract)
	}

	f.clock.Set(f.installments(t, contracts[0].ID)[0].DueAt)
	peer := &fallbackRacePeer{
		lookups:         make(map[model.ExternalMerchantEntitlementID]int),
		initialReads:    make(chan struct{}),
		winnerCommitted: make(chan struct{}),
	}
	makeWorker := func(pool repo.Pool) *SettlementLifecycle {
		w, err := NewSettlementLifecycle(
			pool,
			commandreceiptrp.New(),
			financialcommandexecutionrp.New(),
			f.clock,
			peer,
			"fixture-provider",
		)
		require.NoError(t, err)
		return w
	}
	type outcome struct {
		result ProcessResult
		err    error
	}
	done := make(chan outcome, 2)
	for _, uc := range []*UseCase{one, two} {
		w := makeWorker(uc.pool)
		go func(uc *UseCase, w *SettlementLifecycle) {
			got, err := uc.ProcessDue(f.ctx, w)
			done <- outcome{got, err}
		}(uc, w)
	}

	a, b := <-done, <-done
	t.Logf(
		"race: a=%+v err=%v b=%+v err=%v",
		a.result,
		a.err,
		b.result,
		b.err,
	)
	require.Equal(t, 2, a.result.Claimed+b.result.Claimed)
	require.Equal(t, 1, a.result.Sent+b.result.Sent)
	require.Equal(t, 1, a.result.Released+b.result.Released)
	require.Zero(t, a.result.ManualReview+b.result.ManualReview)
	require.NotEqual(t, a.err == nil, b.err == nil)
	require.Len(t, peer.activations, 2)
	require.Len(t, peer.requests, 1)
	var loser model.MerchantSettlementInstallment
	for _, contract := range contracts {
		row := f.installments(t, contract.ID)[0]
		if contract.FinancialMerchantEntitlementID.String() == peer.winnerEntitlement {
			require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
		} else {
			loser = row
			require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
			require.EqualValues(t, 1, row.PreDispatchAttemptCount)
			require.NotNil(t, row.NextDispatchAt)
		}
	}

	f.clock.Set(*loser.NextDispatchAt)
	got, err := two.ProcessDue(f.ctx, makeWorker(otherPool))
	require.NoError(t, err)
	require.Equal(t, 1, got.Sent)
	require.Len(t, peer.activations, 2)
	require.Len(t, peer.requests, 2)
	require.NotEqual(t, peer.requests[0].RequestID, peer.requests[1].RequestID)
	require.NotEqual(t, peer.requests[0].EntitlementID, peer.requests[1].EntitlementID)
	for _, cmd := range peer.requests {
		require.Equal(t, peer.winner, cmd.Position)
	}

	got, err = one.ProcessDue(f.ctx, makeWorker(one.pool))
	require.NoError(t, err)
	require.Zero(t, got.Sent)
	require.Len(t, peer.requests, 2)
}

func TestSharedFallbackLookupClaimFencesPostgreSQL(t *testing.T) {
	for _, scenario := range []string{"shutdown", "rollback", "newer_generation", "refund_and_healthy_batch", "cancellation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "fallback-fence", f.client)
			uc.settings.BatchSize = 1
			uc.settings.ReconcileDelay = 10 * time.Minute
			contract := f.contract(t)
			f.activate(t, uc, contract)
			merchant := seedRefundWorkerEntitlement(t, f, contract)
			row := f.installments(t, contract.ID)[0]
			f.clock.Set(row.DueAt)
			ctx, cancel := context.WithCancel(f.ctx)
			defer cancel()
			otherPool, err := postgres.NewPool(f.ctx, f.pool.Pool.Config().Copy())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, otherPool.Close()) })
			other := f.useCase(t, "fallback-successor", f.client)
			other.pool = otherPool
			other.settings.BatchSize = 1
			other.settings.ReconcileDelay = 10 * time.Minute
			winner := extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}
			negative := fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}}
			active := fallbackLookupReply{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: winner}}
			timeout := fallbackLookupReply{err: context.DeadlineExceeded}
			if scenario == "shutdown" {
				timeout.err = context.Canceled
			}

			peer := &fallbackPositionPeer{
				refundClaimPeer: refundClaimPeer{pointTestPeer: pointTestPeer{
					activateErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil),
				}, observedAt: f.clock.Now()},
				replies: []fallbackLookupReply{negative, timeout, active},
			}
			var successorRow model.MerchantSettlementInstallment
			var healthy model.Contract
			peer.beforeReply = func(n int) {
				if n != 2 {
					return
				}

				switch scenario {
				case "shutdown":
					cancel()

				case "rollback":
					f.exec(t, `CREATE FUNCTION fail_fallback_schedule() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
						IF NEW.next_dispatch_at IS NOT NULL AND OLD.status = 'claimed' THEN RAISE EXCEPTION 'injected retry scheduling failure'; END IF;
						RETURN NEW; END $$`)
					f.exec(t, `CREATE TRIGGER fail_fallback_schedule BEFORE UPDATE ON merchant_settlement_installments FOR EACH ROW EXECUTE FUNCTION fail_fallback_schedule()`)

				case "newer_generation":
					current := f.installments(t, contract.ID)[0]
					f.clock.Set(*current.ClaimUntil)
					claimed, err := other.claimDue(f.ctx)
					require.NoError(t, err)
					require.Len(t, claimed, 1)
					released, err := other.releaseOwnedClaimWithPolicy(f.ctx, claimed[0], preDispatchRelease{retryReason: "pre_dispatch_retry_transient", countFailure: true})
					require.NoError(t, err)
					require.True(t, released)
					successorRow = f.installments(t, contract.ID)[0]

				case "refund_and_healthy_batch":
					require.NoError(t, other.AcceptAuthoritativeRefund(f.ctx, preDispatchRefundEvent(f, contract, merchant, 1, 0)))
					healthy = f.contract(t)
					f.activate(t, other, healthy)
					seedRefundWorkerEntitlement(t, f, healthy)

				case "cancellation":
					require.ErrorIs(t, startRecoveryTestCancellation(t, f, other, contract.ID), ErrSettlementInFlight)
				}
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
			got, err := uc.ProcessDue(ctx, w)
			require.ErrorIs(t, err, timeout.err)
			require.Zero(t, got.ManualReview)
			require.Len(t, peer.positionCalls, 1)
			require.Empty(t, peer.requests)
			persisted := f.installments(t, contract.ID)[0]
			requireNoPayoutJournal(t, f, row.ID)
			switch scenario {
			case "shutdown":
				require.Equal(t, 1, got.Released)
				require.Nil(t, persisted.NextDispatchAt)
				require.Nil(t, persisted.ClaimOwner)
				require.Nil(t, persisted.LastErrorCode)
				require.Zero(t, persisted.PreDispatchAttemptCount)

			case "rollback":
				require.ErrorContains(t, err, "injected retry scheduling failure")
				require.Zero(t, got.Released)
				require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, persisted.Status)
				require.NotNil(t, persisted.ClaimOwner)
				require.Nil(t, persisted.NextDispatchAt)
				require.Zero(t, persisted.PreDispatchAttemptCount)
				f.exec(t, "DROP TRIGGER fail_fallback_schedule ON merchant_settlement_installments")
				f.clock.Set(*persisted.ClaimUntil)

			case "newer_generation":
				require.Zero(t, got.Released)
				require.Equal(t, successorRow.ClaimGeneration, persisted.ClaimGeneration)
				require.Equal(t, successorRow.NextDispatchAt, persisted.NextDispatchAt)
				require.Equal(t, successorRow.PreDispatchAttemptCount, persisted.PreDispatchAttemptCount)
				require.Equal(t, successorRow.LastErrorCode, persisted.LastErrorCode)
				f.clock.Set(*persisted.NextDispatchAt)

			case "refund_and_healthy_batch":
				require.Equal(t, 1, got.Released)
				require.NotNil(t, persisted.NextDispatchAt)
				require.NoError(t, other.ProcessAuthoritativeRefunds(f.ctx))
				canceled := f.installments(t, contract.ID)[0]
				require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, canceled.Status)
				require.Nil(t, canceled.NextDispatchAt)
				got, err = other.ProcessDue(f.ctx, w)
				require.NoError(t, err)
				require.Equal(t, 1, got.Sent)
				require.Equal(t, healthy.ID.String(), peer.requests[0].SourceID)
				requireNoPayoutJournal(t, f, row.ID)
				return

			case "cancellation":
				require.Equal(t, 1, got.Released)
				require.NotNil(t, persisted.NextDispatchAt)
				require.NoError(t, startRecoveryTestCancellation(t, f, other, contract.ID))
				var outcome CancelOutcome
				require.NoError(t, otherPool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
					return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
						cq := other.contract.Tx(tx)
						_, err := cq.LockByID(ctx, contract.ID)
						if err != nil {
							return err
						}

						outcome, err = other.CancelForContractTx(ctx, tx, contract.ID)
						return err
					})
				}))
				require.False(t, outcome.Blocked)
				canceled := f.installments(t, contract.ID)[0]
				require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, canceled.Status)
				require.Nil(t, canceled.NextDispatchAt)
				f.clock.Set(*persisted.NextDispatchAt)
				got, err = other.ProcessDue(f.ctx, w)
				require.NoError(t, err)
				require.Zero(t, got.Claimed)
				require.Empty(t, peer.requests)
				return
			}

			w, err = NewSettlementLifecycle(
				otherPool,
				commandreceiptrp.New(),
				financialcommandexecutionrp.New(),
				f.clock,
				peer,
				"fixture-provider",
			)
			require.NoError(t, err)
			got, err = other.ProcessDue(f.ctx, w)
			require.NoError(t, err)
			require.Equal(t, 1, got.Sent)
			require.Len(t, peer.positionCalls, 1)
			require.Len(t, peer.requests, 1)
			require.Equal(t, winner, peer.requests[0].Position)
		})
	}
}

func TestSharedFallbackLookupPersistedConflictPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "fallback-conflict", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	seedRefundWorkerEntitlement(t, f, contract)
	row := f.installments(t, contract.ID)[0]
	f.clock.Set(row.DueAt)
	executions := financialcommandexecutionrp.New()
	entitlementID := commandreceipt.MerchantEntitlementCommandID(contract.ID)
	peer := &fallbackPositionPeer{
		refundClaimPeer: refundClaimPeer{pointTestPeer: pointTestPeer{
			activateErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil),
		}},
		replies: []fallbackLookupReply{{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}}},
		afterActivation: func() {
			conflictPointExecution(
				t,
				f.pool,
				executions,
				entitlementID,
				json.RawMessage(`{"MerchantEntitlementID":"`+uuid.NewString()+`"}`),
				f.clock.Now(),
			)
		},
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		executions,
		f.clock,
		peer,
		"fixture-provider",
	)
	require.NoError(t, err)
	got, err := uc.ProcessDue(f.ctx, w)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Equal(t, 1, got.ManualReview)
	require.Equal(t, 1, got.Released)
	persisted := f.installments(t, contract.ID)[0]
	require.Equal(t, repo.MerchantSettlementResultMismatch, derefString(persisted.LastErrorCode))
	require.Nil(t, persisted.NextDispatchAt)
	require.Len(t, peer.lookupCalls, 1, "the current prerequisite conflict prevents the outbound fallback read")
	require.Len(t, peer.positionCalls, 1)
	require.Empty(t, peer.requests)
	requireNoPayoutJournal(t, f, row.ID)
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			execution, err := executions.Lock(ctx, tx, entitlementID)
			if err != nil {
				return err
			}

			require.True(t, execution.HasFinancialConflict())
			return nil
		})
	}))
}

type mixedFallbackPeer struct {
	fallbackPositionPeer
	healthy model.ExternalMerchantEntitlementID
	active  extmerchantsettlement.PositionLookupResult
}

func (p *mixedFallbackPeer) LookupSettlementPosition(ctx context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	if id == p.healthy {
		p.lookupCalls = append(p.lookupCalls, id)
		return p.active, nil
	}

	return p.fallbackPositionPeer.LookupSettlementPosition(ctx, id)
}

func TestSharedFallbackLookupMixedBatchPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "fallback-mixed", f.client)
	uc.settings.BatchSize = 2
	uc.settings.ReconcileDelay = 10 * time.Minute
	bad, healthy := f.contract(t), f.contract(t)
	for _, contract := range []model.Contract{bad, healthy} {
		f.activate(t, uc, contract)
		seedRefundWorkerEntitlement(t, f, contract)
	}

	f.clock.Set(f.installments(t, bad.ID)[0].DueAt)
	active := extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}}
	p := &mixedFallbackPeer{
		fallbackPositionPeer: fallbackPositionPeer{
			refundClaimPeer: refundClaimPeer{pointTestPeer: pointTestPeer{
				activateErr: extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil),
			}},
			replies: []fallbackLookupReply{
				{result: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}},
				{err: context.DeadlineExceeded},
				{result: active},
			},
		},
		healthy: *healthy.FinancialMerchantEntitlementID,
		active:  active,
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		p,
		"fixture-provider",
	)
	require.NoError(t, err)
	got, err := uc.ProcessDue(f.ctx, w)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 2, got.Claimed)
	require.Equal(t, 1, got.Released)
	require.Equal(t, 1, got.Sent)
	require.Zero(t, got.ManualReview)
	require.Len(t, p.requests, 1)
	require.Equal(t, healthy.ID.String(), p.requests[0].SourceID)
	deferred := f.installments(t, bad.ID)[0]
	require.NotNil(t, deferred.NextDispatchAt)
	f.clock.Set(*deferred.NextDispatchAt)
	got, err = uc.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Equal(t, 1, got.Sent)
	require.Len(t, p.positionCalls, 1)
	require.Len(t, p.requests, 2)
	require.Equal(t, bad.ID.String(), p.requests[1].SourceID)
}
