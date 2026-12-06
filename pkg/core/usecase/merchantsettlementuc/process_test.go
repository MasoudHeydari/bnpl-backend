package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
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

	resultB, err := workerB.ProcessDue(ctx)
	require.NoError(t, err)
	require.Zero(t, resultB.Claimed)
	require.Empty(t, h.client.executeKeys())

	// Worker A stalls past its lease; worker B takes the row over.
	h.clock.Set(due.Add(time.Hour + 6*time.Minute))

	resultB, err = workerB.ProcessDue(ctx)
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

func TestProcessDue_TimeoutIsNotTerminalAndRetryReusesIdempotencyKey(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))
	h.activate(uc)

	due := h.installments()[0].DueAt
	h.clock.Set(due.Add(time.Hour))
	h.client.executeErrs = []error{cerr.ServiceUnavailable(context.DeadlineExceeded)}

	result, err := uc.ProcessDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Unresolved)
	require.Zero(t, result.Sent)
	require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, h.installments()[0].Status)

	// The lease is the retry backoff: nothing is re-executed while it holds.
	result, err = uc.ProcessDue(ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed)
	require.Len(t, h.client.executeKeys(), 1)

	h.clock.Set(due.Add(time.Hour + 6*time.Minute))

	result, err = uc.ProcessDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Sent)

	keys := h.client.executeKeys()
	require.Len(t, keys, 2)
	require.Equal(t, keys[0], keys[1])
	require.Equal(t, InstallmentIdempotencyKey(h.plan().ID, 1), keys[0])

	row := h.installments()[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)

	h.client.succeed(t, row, h.clock.Now())

	result, err = uc.ProcessDue(ctx)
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

	for run := 0; run < 2; run++ {
		result, err := uc.ProcessDue(ctx)
		require.NoError(t, err)
		require.True(t, result.NotSupported)
		require.Equal(t, 2, result.Claimed)
		require.Equal(t, 2, result.Released)
		require.Zero(t, result.Sent)
		require.Zero(t, result.Succeeded)
	}

	for _, row := range h.installments() {
		require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, row.Status)
		require.Nil(t, row.ClaimOwner)
		require.Nil(t, row.SucceededAt)
	}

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

	result, err := uc.ProcessDue(ctx)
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

	result, err := uc.ProcessDue(ctx)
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

	result, err = uc.ProcessDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	plan := h.plan()
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, plan.Status, "a late success never revives the plan")
	require.Equal(t, sent.AmountMinor, plan.RecoverableAmountMinor)
	require.Contains(t, string(plan.Metadata), "late_success_after_cancel")
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, h.installments()[0].Status)

	// Replaying the reconcile does not double-count the recoverable amount.
	result, err = uc.ProcessDue(ctx)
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
