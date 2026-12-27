//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type fallbackLookupReply struct {
	result extmerchantsettlement.PositionLookupResult
	err    error
}

type fallbackPositionPeer struct {
	refundClaimPeer
	replies []fallbackLookupReply
}

func (p *fallbackPositionPeer) LookupSettlementPosition(_ context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	p.lookupCalls = append(p.lookupCalls, id)
	if len(p.replies) == 0 {
		return extmerchantsettlement.PositionLookupResult{}, errors.New("unexpected lookup")
	}

	reply := p.replies[0]
	p.replies = p.replies[1:]
	return reply.result, reply.err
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
	t.Logf("first: status=%s reason=%s attempts=%d next=%v owner=%v generation=%d execution=%s execution_generation=%d tokens=%s rejection=%s lookups=%d activations=%d payouts=%d process=%+v err=%v",
		row.Status, derefString(row.LastErrorCode), row.PreDispatchAttemptCount, row.NextDispatchAt, row.ClaimOwner, row.ClaimGeneration,
		executionStatus, generation, tokens, rejectJSON, len(peer.lookupCalls), len(peer.positionCalls), len(peer.requests), got, err)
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
