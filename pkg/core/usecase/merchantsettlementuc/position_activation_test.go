package merchantsettlementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestSharedPositionResolution(t *testing.T) {
	t.Parallel()
	h := newHarness(t, settlementAzarFifth)
	verifySharedPositionResolution(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func verifySharedPositionResolution(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()
	ctx := t.Context()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	newSale := func(t *testing.T) PositionLookupIntent {
		t.Helper()
		sale := PositionLookupIntent{
			ContractID:    model.ContractID(uuid.New()),
			MerchantID:    model.ExternalMerchantID(uuid.New()),
			EntitlementID: mustPointEntitlement(t, uuid.NewString()),
		}
		seedPointEntitlement(t, pool, executions, PositionActivationIntent{
			ContractID: sale.ContractID,
			Command: extmerchantsettlement.NewPositionCommand{
				EntitlementID: sale.EntitlementID.String(), MerchantID: sale.MerchantID,
			},
		}, model.SettlementDestinationReference{}, clk.Now())
		return sale
	}
	newWorker := func(t *testing.T, peer *pointTestPeer) *SettlementLifecycle {
		t.Helper()
		worker, err := NewSettlementLifecycle(
			pool,
			receipts,
			executions,
			clk,
			peer,
			"confirmed-payout-provider",
		)
		require.NoError(t, err)
		return worker
	}
	negative := extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}
	active := extmerchantsettlement.PositionLookupResult{
		Outcome:  extmerchantsettlement.PositionLookupActive,
		Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 13},
	}

	t.Run("existing active without activation receipt", func(t *testing.T) {
		sale := newSale(t)
		peer := &pointTestPeer{lookupResult: active}
		resolved, err := newWorker(t, peer).ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, active, resolved.Result)
		require.Equal(t, sale, resolved.Intent)
		require.Empty(t, peer.positionCalls)
	})

	t.Run("new activation and latest higher version", func(t *testing.T) {
		sale := newSale(t)
		candidate := activationIntent(sale)
		current := extmerchantsettlement.PositionLookupResult{
			Outcome:  extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: candidate.Command.PositionID, Version: 3},
		}
		peer := &pointTestPeer{lookupResponses: []extmerchantsettlement.PositionLookupResult{negative, current}}
		worker := newWorker(t, peer)
		got, err := worker.ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, current, got.Result)
		require.Equal(t, []extmerchantsettlement.NewPositionCommand{candidate.Command}, peer.positionCalls)
	})

	t.Run("generic failed precondition then winner", func(t *testing.T) {
		sale := newSale(t)
		peer := &pointTestPeer{
			lookupResponses: []extmerchantsettlement.PositionLookupResult{negative, active},
			activateErr:     extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, errors.New("generic FC precondition")),
		}
		worker := newWorker(t, peer)
		got, err := worker.ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, active, got.Result)
		require.Len(t, peer.positionCalls, 1)
		require.Equal(t, activationIntent(sale).Command, peer.positionCalls[0])
		peer.lookupResult = active
		got, err = newWorker(t, peer).ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, active, got.Result)
		require.Len(t, peer.positionCalls, 1)
	})

	t.Run("failed precondition with no winner is not success", func(t *testing.T) {
		sale := newSale(t)
		failure := extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, errors.New("generic FC precondition"))
		peer := &pointTestPeer{lookupResult: negative, activateErr: failure}
		worker := newWorker(t, peer)
		_, err := worker.ResolvePosition(ctx, sale)
		require.ErrorIs(t, err, failure)
		require.Len(t, peer.positionCalls, 1)
		// A persisted rejection is not an acceptance and is not retried as
		// a fresh write. Only a later authoritative positive lookup can proceed.
		_, err = newWorker(t, peer).ResolvePosition(ctx, sale)
		require.True(t, isActivationPrecondition(err))
		require.Len(t, peer.positionCalls, 1)
		peer.lookupResult = active
		got, err := newWorker(t, peer).ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, active, got.Result)
		require.Len(t, peer.positionCalls, 1)
	})

	t.Run("ineligible or unavailable never activates", func(t *testing.T) {
		sale := newSale(t)
		peer := &pointTestPeer{lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupIneligible}}
		worker := newWorker(t, peer)
		_, err := worker.ResolvePosition(ctx, sale)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict))
		peer.lookupErr = context.DeadlineExceeded
		_, err = worker.ResolvePosition(ctx, sale)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Empty(t, peer.positionCalls)
	})

	t.Run("timeout recovers the first activation command", func(t *testing.T) {
		sale := newSale(t)
		peer := &pointTestPeer{failFirst: true}
		_, err := newWorker(t, peer).ResolvePosition(ctx, sale)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		resolved, err := newWorker(t, peer).ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, activationIntent(sale).Command.PositionID, resolved.Result.Position.ID)
		require.Len(t, peer.positionCalls, 2)
		require.Equal(t, peer.positionCalls[0], peer.positionCalls[1])
		_, err = newWorker(t, peer).ResolvePosition(ctx, sale)
		require.NoError(t, err)
		require.Len(t, peer.positionCalls, 2)
	})
}

func TestPositionFallbackActionableFailure(t *testing.T) {
	historical := extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, errors.New("original activation rejected"))
	current := extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, context.DeadlineExceeded)
	err := &positionFallbackLookupError{activation: historical, lookup: current}
	require.ErrorContains(t, err, "original activation rejected")
	require.ErrorIs(t, err, current)
	require.NotErrorIs(t, err, historical)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, isActivationPrecondition(err))
	require.Empty(t, payoutManualReviewReason(err))
	require.Equal(t, preDispatchRelease{retryReason: "pre_dispatch_retry_ambiguous", countFailure: true}, classifyPreDispatchRelease(t.Context(), err))

	for _, tc := range []struct {
		name  string
		err   error
		allow bool
	}{
		{"clean rejection", historical, true},
		{"recorded rejection", storedActivationRejection("test", extcheckoutpayment.FailureClassPermanentFailedPrecondition), true},
		{"budget", errors.Join(historical, cerr.ServiceUnavailable(commandreceipt.ErrFinancialDispatchBudgetExhausted)), true},
		{"evidence conflict", errors.Join(historical, cerr.Conflict(commandreceipt.ErrFinancialEvidenceConflict)), false},
		{"idempotency conflict", errors.Join(historical, cerr.IdempotencyConflict(nil)), false},
		{"failed persistence", errors.Join(historical, errors.New("database transaction failed")), false},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.allow, canLookupAfterActivationRejection(tc.err)) })
	}
}
