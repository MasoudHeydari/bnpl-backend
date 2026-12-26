//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// recoveryStatusStub returns the recorded result for the original key only.
type recoveryStatusStub struct {
	result extmerchantsettlement.GetRecoveryStatusResult
}

func (s *recoveryStatusStub) GetRecoveryStatus(
	_ context.Context,
	in extmerchantsettlement.GetRecoveryStatusInput,
) (extmerchantsettlement.GetRecoveryStatusResult, error) {
	if in.IdempotencyKey != s.result.IdempotencyKey {
		return extmerchantsettlement.GetRecoveryStatusResult{Status: extmerchantsettlement.StatusUnknown}, nil
	}

	return s.result, nil
}

func TestPostgreSQLSettlement_RecoveryDispatchFencesCancellationAndReconcilesWithoutResend(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	entered := make(chan extmerchantsettlement.AdjustInput, 1)
	release := make(chan struct{})
	rec := &recordingAdjustClient{
		Client: f.client,
		adjust: func(in extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
			entered <- in
			select {
			case <-release:
				return extmerchantsettlement.AdjustResult{}, context.DeadlineExceeded

			case <-f.ctx.Done():
				return extmerchantsettlement.AdjustResult{}, f.ctx.Err()
			}
		},
	}
	status := &recoveryStatusStub{}
	uc := f.useCaseWithRecovery(t, "worker-before-timeout", rec, status)
	contract, plan, delta := preparePendingRecovery(t, f, uc)
	summary := recoverySummary(t, f, plan.ID)
	require.Zero(t, summary.RequestedAmountMinor)
	require.Equal(t, delta, summary.OutstandingAmountMinor)

	require.NoError(t, uc.ReconcileRecoveries(f.ctx))
	require.Empty(t, rec.keys)
	require.Zero(t, recoverySummary(t, f, plan.ID).RequestedAmountMinor)

	done := make(chan error, 1)
	go func() { done <- uc.ProcessRecoveries(f.ctx) }()
	var dispatched extmerchantsettlement.AdjustInput
	select {
	case dispatched = <-entered:

	case err := <-done:
		t.Fatalf("first dispatch did not reach the provider: %v", err)

	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}

	// The worker is blocked on the fake network, not on a DB transaction.
	// A separate connection reads its already committed financial intent.
	require.ErrorIs(t, startRecoveryTestCancellation(t, f, uc, contract.ID), ErrRecoveryCancellationOverlap)
	summary = recoverySummary(t, f, plan.ID)
	require.Equal(t, delta, summary.RequestedAmountMinor)
	require.Zero(t, summary.SucceededAmountMinor)
	close(release)
	require.NoError(t, <-done)

	restarted := f.useCaseWithRecovery(t, "worker-after-timeout", rec, status)
	f.clock.Set(f.clock.Now().Add(11 * time.Minute))
	require.NoError(t, restarted.ReconcileRecoveries(f.ctx))
	require.Equal(t, []string{dispatched.IdempotencyKey}, rec.keys, "unknown lookup cannot cause a second financial command")

	status.result = extmerchantsettlement.GetRecoveryStatusResult{
		Status:                 extmerchantsettlement.StatusFailed,
		AdjustmentID:           "recovery-1",
		IdempotencyKey:         dispatched.IdempotencyKey,
		SourceType:             dispatched.SourceType,
		SourceID:               dispatched.SourceID,
		ExternalMerchantID:     dispatched.ExternalMerchantID,
		MerchantEntitlementID:  dispatched.MerchantEntitlementID,
		Currency:               dispatched.Currency,
		RecoverableAmountMinor: dispatched.RecoverableAmountMinor,
		ResultRef:              "provider-result-1",
		OccurredAt:             f.clock.Now(),
	}
	f.clock.Set(f.clock.Now().Add(11 * time.Minute))
	require.NoError(t, restarted.ReconcileRecoveries(f.ctx))
	require.Equal(t, delta, recoverySummary(t, f, plan.ID).OutstandingAmountMinor, "nonfinal failure is not an economic result")
	require.ErrorIs(t, startRecoveryTestCancellation(t, f, uc, contract.ID), ErrRecoveryCancellationOverlap)

	status.result.Status = extmerchantsettlement.StatusSucceeded
	status.result.OccurredAt = f.clock.Now()
	f.clock.Set(f.clock.Now().Add(60 * time.Minute))
	require.NoError(t, restarted.ReconcileRecoveries(f.ctx))
	summary = recoverySummary(t, f, plan.ID)
	require.Equal(t, delta, summary.SucceededAmountMinor)
	require.Zero(t, summary.OutstandingAmountMinor)
	require.ErrorIs(t, startRecoveryTestCancellation(t, f, uc, contract.ID), ErrRecoveryCancellationOverlap, "known recovery cannot be assumed to be deducted by reversal")
	require.Len(t, rec.keys, 1)
}

func TestPostgreSQLSettlement_CancellationIntentFencesUndispatchedRecovery(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "recovery-worker", f.client)
	contract, plan, delta := preparePendingRecovery(t, f, uc)

	require.NoError(t, startRecoveryTestCancellation(t, f, uc, contract.ID))
	require.NoError(t, uc.ProcessRecoveries(f.ctx))
	require.Empty(t, f.client.adjusts)
	summary := recoverySummary(t, f, plan.ID)
	require.Zero(t, summary.RequestedAmountMinor, "pending commercial obligation was never dispatched")
	require.Equal(t, delta, summary.OutstandingAmountMinor)
	require.False(t, summary.CancellationRequiresReview)
}

func preparePendingRecovery(
	t *testing.T,
	f *pgSettlementFixture,
	uc *UseCase,
) (model.Contract, model.MerchantSettlementPlan, uint64) {
	t.Helper()

	contract := f.contract(t)
	f.activate(t, uc, contract)
	f.clock.Set(f.installments(t, contract.ID)[0].DueAt.Add(time.Hour))
	sent, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, sent.Sent)
	f.client.succeed(t, f.installments(t, contract.ID)[0], f.clock.Now())
	f.clock.Set(f.clock.Now().Add(10 * time.Minute))
	finished, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, finished.Succeeded)

	refund, err := uc.AdjustForRefund(f.ctx, AdjustForRefundInput{
		ContractID:                contract.ID,
		RemainingGrossAmountMinor: 30_000_000,
		AdjustmentKey:             "recovery-cancellation-refund",
	})
	require.NoError(t, err)
	require.Positive(t, refund.RecoverableDeltaAmountMinor)

	return contract, f.plan(t, contract.ID), refund.RecoverableDeltaAmountMinor
}

func startRecoveryTestCancellation(
	t *testing.T,
	f *pgSettlementFixture,
	uc *UseCase,
	contractID model.ContractID,
) error {
	t.Helper()

	return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := contractrp.New().Tx(tx)
			if _, err := contractQ.LockByID(ctx, contractID); err != nil {
				return err
			}

			if err := uc.EnsureCancelableTx(ctx, tx, contractID); err != nil {
				return err
			}

			now := f.clock.Now().UTC()
			_, err := contractQ.MarkCanceling(
				ctx,
				contractID,
				uuid.NewString(),
				model.CustomerRequestedContractCancellationReason,
				"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				uuid.NewString(),
				model.TenantID(uuid.New()),
				model.ContextID(uuid.New()),
				now,
				now,
			)

			return err
		})
	})
}

func recoverySummary(
	t *testing.T,
	f *pgSettlementFixture,
	planID model.MerchantSettlementPlanID,
) model.MerchantSettlementAdjustmentSummary {
	t.Helper()

	var summary model.MerchantSettlementAdjustmentSummary
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			recoveryQ := merchantsettlementadjustmentrp.New().Tx(tx)

			var err error
			summary, err = recoveryQ.SummaryByPlanID(ctx, planID)

			return err
		})
	}))

	return summary
}
