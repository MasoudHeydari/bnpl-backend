package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestAdjustForRefund_FailsClosedWhileExecutionInFlight(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	claimed, err := uc.claimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	refund := AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 40_000_000,
		AdjustmentKey:             "refund-1",
	}
	planBefore := h.plan()

	// Claimed: the worker may already be calling Financial Core.
	_, err = uc.AdjustForRefund(ctx, refund)
	require.ErrorIs(t, err, ErrSettlementInFlight)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	var result ProcessResult
	_, err = uc.executeClaimed(ctx, claimed[0], &result)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)

	// Sent: the amount is bound to an issued Financial Core key.
	_, err = uc.AdjustForRefund(ctx, refund)
	require.ErrorIs(t, err, ErrSettlementInFlight)

	installments := h.installments()
	require.Equal(t, uint64(48_500_000), installments[0].AmountMinor)
	require.Equal(t, uint64(48_500_000), installments[1].AmountMinor)
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, installments[1].Status)
	require.JSONEq(t, string(planBefore.Metadata), string(h.plan().Metadata))
	require.Empty(t, h.client.adjusts)

	h.client.succeed(t, installments[0], h.clock.Now())

	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	// Settled: the refund recomputes at the original 3% rate, cancels the
	// unpaid share, and records the overpayment as recoverable.
	out, err := uc.AdjustForRefund(ctx, refund)
	require.NoError(t, err)
	require.Equal(t, uint64(1_200_000), out.RevisedCommissionAmountMinor)
	require.Equal(t, uint64(38_800_000), out.RevisedNetAmountMinor)
	require.Equal(t, uint64(48_500_000), out.PaidAmountMinor)
	require.Equal(t, uint64(9_700_000), out.RecoverableAmountMinor)
	require.Equal(t, uint64(9_700_000), out.RecoverableDeltaAmountMinor)
	require.False(t, out.RecoverySubmitted)
	require.Empty(t, h.client.adjusts, "refund transaction does not dispatch")
	restarted := h.useCase(defaultSettings("restarted-worker"))
	require.NoError(t, restarted.ProcessRecoveries(ctx))

	installments = h.installments()
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, installments[0].Status)
	require.Equal(t, uint64(48_500_000), installments[0].AmountMinor)
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, installments[1].Status)

	plan := h.plan()
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, plan.Status)
	require.Equal(t, uint64(9_700_000), plan.RecoverableAmountMinor)
	require.Equal(t, model.AdjustedMerchantCommissionStatus, h.commission().Status)

	require.Len(t, h.client.adjusts, 1)
	require.Equal(t, int64(9_700_000), h.client.adjusts[0].RecoverableAmountMinor)
	require.Equal(t, AdjustmentIdempotencyKey(plan.ID, "refund-1"), h.client.adjusts[0].IdempotencyKey)
	require.Equal(t, testEntitlementID, h.client.adjusts[0].MerchantEntitlementID)

	// A replay returns the durable original revision without dispatching again.
	replay, err := uc.AdjustForRefund(ctx, refund)
	require.NoError(t, err)
	require.True(t, replay.AlreadyApplied)
	require.True(t, replay.RecoverySubmitted)
	require.Len(t, h.client.adjusts, 1)

	_, err = uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 30_000_000,
		AdjustmentKey:             "refund-1",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func TestAdjustForRefund_MultipleRefundsAfterFullSettlementAreCumulative(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)

	h.client.succeed(t, h.installments()[0], h.clock.Now())
	h.clock.Set(h.clock.Now().Add(10 * time.Minute))

	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, h.plan().Status)

	first, err := uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 80_000_000,
		AdjustmentKey:             "refund-1",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2_400_000), first.RevisedCommissionAmountMinor, "historical 3% rate")
	require.Equal(t, uint64(97_000_000), first.PaidAmountMinor)
	require.Equal(t, uint64(19_400_000), first.RecoverableAmountMinor)
	require.Equal(t, uint64(19_400_000), first.RecoverableDeltaAmountMinor)

	// A newer policy must not influence the refund of an earlier purchase.
	h.policies.publish(
		"v2",
		`{"default_rate_bps":900,"channel_rates":{},"currency":"IRR"}`,
		settlementAzarFifth,
	)

	second, err := uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 50_000_000,
		AdjustmentKey:             "refund-2",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1_500_000), second.RevisedCommissionAmountMinor)
	require.Equal(t, uint64(48_500_000), second.RevisedNetAmountMinor)
	require.Equal(t, uint64(48_500_000), second.RecoverableAmountMinor)
	require.Equal(t, uint64(29_100_000), second.RecoverableDeltaAmountMinor, "only the new overpayment is added")

	// Replaying the first refund after the second changes nothing.
	replay, err := uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 80_000_000,
		AdjustmentKey:             "refund-1",
	})
	require.NoError(t, err)
	require.True(t, replay.AlreadyApplied)

	plan := h.plan()
	require.Equal(t, uint64(48_500_000), plan.RecoverableAmountMinor)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, plan.Status)

	succeeded := h.installments()[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, succeeded.Status)
	require.Equal(t, uint64(97_000_000), succeeded.AmountMinor, "succeeded history is never rewritten")

	require.NoError(t, uc.ProcessRecoveries(ctx))
	adjusts := h.client.adjusts
	require.Len(t, adjusts, 2)
	require.ElementsMatch(t, []int64{19_400_000, 29_100_000}, []int64{adjusts[0].RecoverableAmountMinor, adjusts[1].RecoverableAmountMinor})
	require.NotEqual(t, adjusts[0].IdempotencyKey, adjusts[1].IdempotencyKey)
}

func TestAdjustForRefund_RecoveryNotSupportedIsRecordedLocallyOnly(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	_, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)

	h.client.succeed(t, h.installments()[0], h.clock.Now())
	h.clock.Set(h.clock.Now().Add(10 * time.Minute))

	_, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)

	h.client.notSupported = true

	out, err := uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 80_000_000,
		AdjustmentKey:             "refund-1",
	})
	require.NoError(t, err)
	require.NoError(t, uc.ProcessRecoveries(ctx))
	require.Empty(t, h.client.adjusts)
	for _, row := range h.store.adjustments {
		require.Equal(t, model.MerchantRecoveryUnresolved, row.State)
		require.Nil(t, row.FinancialAdjustmentID)
	}

	require.False(t, out.RecoverySubmitted, "an unsupported recovery is never reported as submitted")
	require.Equal(t, uint64(19_400_000), h.plan().RecoverableAmountMinor)
}

func TestAdjustForRefund_BeforePayoutRedistributesUnpaidNet(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	out, err := uc.AdjustForRefund(ctx, AdjustForRefundInput{
		ContractID:                h.contract.ID,
		RemainingGrossAmountMinor: 80_000_000,
		AdjustmentKey:             "refund-partial",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2_400_000), out.RevisedCommissionAmountMinor)
	require.Equal(t, uint64(77_600_000), out.RevisedNetAmountMinor)
	require.Zero(t, out.RecoverableAmountMinor)
	require.False(t, out.RecoverySubmitted)
	require.Empty(t, h.client.adjusts)

	for _, row := range h.installments() {
		require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, row.Status)
		require.Equal(t, uint64(38_800_000), row.AmountMinor)
	}

	require.Equal(t, model.AdjustedMerchantSettlementPlanStatus, h.plan().Status)

	// The adjusted share is still paid with its original idempotency key.
	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)
	require.Equal(t, []string{InstallmentIdempotencyKey(h.plan().ID, 1)}, h.client.executeKeys())
	require.Equal(t, int64(38_800_000), h.client.executes[0].NetAmountMinor)
}
