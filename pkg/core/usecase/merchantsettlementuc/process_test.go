package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestProcessDue_SecondWorkerCannotClaimLeasedInstallment(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	workerA := h.useCase(defaultSettings("worker-a"))
	workerB := h.useCase(defaultSettings("worker-b"))
	h.activate(workerA)

	due := h.installments()[0].DueAt
	h.clock.Set(due.Add(time.Hour))

	claimedByA, err := workerA.claimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimedByA, 1)

	resultB, err := workerB.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Zero(t, resultB.Claimed)
	require.Empty(t, h.client.executeKeys())

	// Worker A stalls past its lease; worker B takes the row over.
	h.clock.Set(due.Add(time.Hour + 6*time.Minute))

	resultB, err = workerB.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, resultB.Claimed)
	require.Equal(t, 1, resultB.Sent)

	// The stale worker can neither execute again nor overwrite the outcome.
	var resultA ProcessResult
	_, err = workerA.executeClaimed(ctx, claimedByA[0], &resultA)
	require.NoError(t, err)
	require.NoError(t, workerA.markSent(ctx, claimedByA[0], "stale-instruction", "", &resultA))
	require.Equal(t, 1, resultA.Unresolved)
	require.Len(t, h.client.executeKeys(), 1)

	row := h.installments()[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, "fc-instruction:"+row.IdempotencyKey, *row.FinancialSettlementInstructionID)
}

func TestProcessDue_TimeoutIsNotTerminalAndReconcilesOriginalKey(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	due := h.installments()[0].DueAt
	h.clock.Set(due.Add(time.Hour))
	h.client.executeErrs = []error{cerr.ServiceUnavailable(context.DeadlineExceeded)}

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Unresolved)
	require.Zero(t, result.Sent)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, h.installments()[0].Status)

	// The lease is the retry backoff: nothing is re-executed while it holds.
	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed)
	require.Len(t, h.client.executeKeys(), 1)

	h.clock.Set(due.Add(time.Hour + 6*time.Minute))

	keys := h.client.executeKeys()
	require.Equal(t, []string{InstallmentIdempotencyKey(h.plan().ID, 1)}, keys)

	row := h.installments()[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)

	h.client.succeed(t, row, h.clock.Now())

	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, h.installments()[0].Status)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, h.plan().Status)
}

func TestProcessDue_NotSupportedNeverMarksSettled(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.client.notSupported = true
	h.clock.Set(h.installments()[1].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.True(t, result.NotSupported)
	require.Equal(t, 2, result.Claimed)
	require.Equal(t, 1, result.Released)
	require.Equal(t, 1, result.Unresolved)
	require.Zero(t, result.Succeeded)

	var sent int
	for _, row := range h.installments() {
		if row.Status == model.SentMerchantSettlementInstallmentStatus {
			sent++
		}

		require.Nil(t, row.ClaimOwner)
		require.Nil(t, row.SucceededAt)
	}

	require.Equal(t, 1, sent)

	require.Equal(t, model.PendingMerchantSettlementPlanStatus, h.plan().Status)
}

func TestProcessDue_CancelingContractReleasesClaimWithoutExecute(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.setContractStatus(model.CancelingContractStatus)
	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Released)
	require.Empty(t, h.client.executeKeys())
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, h.installments()[0].Status)
}

func TestReconcile_LateSuccessAfterCancelIsRecordedAsRecoverable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)

	// Cancel leaves the in-flight payout alone and cancels the unpaid rest.
	h.setContractStatus(model.CancelingContractStatus)
	outcome, err := uc.CancelForContractTx(ctx, fakeTx{}, h.contract.ID)
	require.NoError(t, err)
	require.False(t, outcome.Blocked)
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, h.plan().Status)
	require.Zero(t, h.plan().RecoverableAmountMinor)

	sent := h.installments()[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, sent.Status)
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, h.installments()[1].Status)

	// Financial Core later confirms the in-flight payout.
	h.client.succeed(t, sent, h.clock.Now())
	h.clock.Set(h.clock.Now().Add(time.Minute))

	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	plan := h.plan()
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, plan.Status, "a late success never revives the plan")
	require.Equal(t, sent.AmountMinor, plan.RecoverableAmountMinor)
	require.Contains(t, string(plan.Metadata), "late_success_after_cancel")
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, h.installments()[0].Status)

	// Replaying the reconcile does not double-count the recoverable amount.
	result, err = uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	require.Zero(t, result.Succeeded)
	require.Equal(t, sent.AmountMinor, h.plan().RecoverableAmountMinor)
}

func TestCancelForContract_BlockedWhileClaimedThenCancelsUnpaid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementTwoMonths)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	claimed, err := uc.claimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	err = uc.EnsureCancelableTx(ctx, fakeTx{}, h.contract.ID)
	require.ErrorIs(t, err, ErrSettlementInFlight)

	outcome, err := uc.CancelForContractTx(ctx, fakeTx{}, h.contract.ID)
	require.NoError(t, err)
	require.True(t, outcome.Blocked)
	require.Equal(t, model.PendingMerchantSettlementPlanStatus, h.plan().Status)

	// The worker sees the canceling contract and releases its claim.
	h.setContractStatus(model.CancelingContractStatus)

	var result ProcessResult
	_, err = uc.executeClaimed(ctx, claimed[0], &result)
	require.NoError(t, err)
	require.Equal(t, 1, result.Released)
	require.Empty(t, h.client.executeKeys())

	outcome, err = uc.CancelForContractTx(ctx, fakeTx{}, h.contract.ID)
	require.NoError(t, err)
	require.False(t, outcome.Blocked)

	for _, row := range h.installments() {
		require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, row.Status)
	}

	plan := h.plan()
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, plan.Status)
	require.Zero(t, plan.RecoverableAmountMinor)
	require.Equal(t, model.CanceledMerchantCommissionStatus, h.commission().Status)
}

func TestFinancialResultNeedsExactCorrelation(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-authority"))
	h.activate(uc)
	h.clock.Set(h.installments()[0].DueAt.Add(time.Hour))

	ctx := context.Background()
	_, err := uc.processLegacyFixtureDue(ctx)
	require.NoError(t, err)
	row := h.installments()[0]
	net, err := model.AmountMinorInt64(row.AmountMinor)
	require.NoError(t, err)
	h.clock.Set(h.clock.Now().Add(time.Minute))
	now := h.clock.Now()
	valid := exactStatus(row, extmerchantsettlement.StatusSucceeded, now, net)

	cases := map[string]func(*extmerchantsettlement.GetStatusResult){
		"instruction": func(r *extmerchantsettlement.GetStatusResult) { r.InstructionID = "another-instruction" },
		"key":         func(r *extmerchantsettlement.GetStatusResult) { r.IdempotencyKey = "another-key" },
		"source type": func(r *extmerchantsettlement.GetStatusResult) { r.SourceType = "other" },
		"source id":   func(r *extmerchantsettlement.GetStatusResult) { r.SourceID = "other" },
		"merchant":    func(r *extmerchantsettlement.GetStatusResult) { r.ExternalMerchantID = "other" },
		"entitlement": func(r *extmerchantsettlement.GetStatusResult) { r.MerchantEntitlementID = "other" },
		"currency":    func(r *extmerchantsettlement.GetStatusResult) { r.Currency = "" },
		"net":         func(r *extmerchantsettlement.GetStatusResult) { r.NetAmountMinor++ },
		"timestamp":   func(r *extmerchantsettlement.GetStatusResult) { r.OccurredAt = nil },
	}

	for label, mutate := range cases {
		t.Run(label, func(t *testing.T) {
			result := valid
			mutate(&result)
			var outcome ProcessResult
			require.NoError(t, uc.applySucceeded(t.Context(), row, result, &outcome))
			require.Equal(t, 1, outcome.Mismatched)
			stored, err := (installmentQ{s: h.store}).GetByID(t.Context(), row.ID)
			require.NoError(t, err)
			require.Equal(t, model.SentMerchantSettlementInstallmentStatus, stored.Status)
		})
	}

	invalidFailure := valid
	invalidFailure.Status = extmerchantsettlement.StatusFailed
	invalidFailure.DefinitivelyNotSettled = true
	invalidFailure.ExternalMerchantID = "another-merchant"
	var failure ProcessResult
	require.NoError(t, uc.applyFailed(ctx, row, invalidFailure, &failure))
	require.Equal(t, 1, failure.Mismatched)
	require.Zero(t, failure.Failed)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, h.installments()[0].Status)

	var outcome ProcessResult
	require.NoError(t, uc.applySucceeded(ctx, row, valid, &outcome))
	require.Equal(t, 1, outcome.Succeeded)
	require.Equal(t, now, *h.installments()[0].SucceededAt)
	require.NoError(t, uc.applySucceeded(ctx, row, valid, &outcome))
	require.Equal(t, 1, outcome.Succeeded)
}
