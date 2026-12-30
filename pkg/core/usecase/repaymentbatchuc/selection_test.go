package repaymentbatchuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentselection"
)

func monthlyTestInstallment(order int, status model.InstallmentStatus, due time.Time) model.Installment {
	return model.Installment{
		ID:               model.InstallmentID(uuid.New()),
		InstallmentOrder: order,
		Status:           status,
		DueAt:            due,
	}
}

func TestRepaymentSelectionRequiresAllOverdueProducts(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Fatal(err)
	}

	due := time.Date(2026, time.November, 5, 23, 59, 59, 0, loc)
	monthly := monthlyTestInstallment(1, model.DueInstallmentStatus, due)
	monthly.GracePeriodDays = 0
	four := monthlyTestInstallment(2, model.OverdueInstallmentStatus, due)
	selection := map[model.InstallmentID]struct{}{monthly.ID: {}}
	now := time.Date(2026, time.November, 6, 0, 0, 0, 0, loc)
	if err := requireAllOverdueInstallments(selection, []model.Installment{monthly, four}, now, loc); err == nil {
		t.Fatal("repayment skipped another overdue installment")
	}

	selection[four.ID] = struct{}{}
	if err := requireAllOverdueInstallments(selection, []model.Installment{monthly, four}, now, loc); err != nil {
		t.Fatal(err)
	}

	before := time.Date(2026, time.November, 5, 20, 0, 0, 0, loc)
	delete(selection, monthly.ID)
	if err := requireAllOverdueInstallments(selection, []model.Installment{monthly, four}, before, loc); err != nil {
		t.Fatal("not-yet-overdue monthly installment was forced into payment: ", err)
	}
}

func TestRepaymentSelectionRequiresConsecutiveUnpaidInstallments(t *testing.T) {
	now := time.Date(2026, time.November, 5, 23, 59, 59, 0, time.UTC)
	first := monthlyTestInstallment(1, model.PaidInstallmentStatus, now)
	second := monthlyTestInstallment(2, model.DueInstallmentStatus, now)
	third := monthlyTestInstallment(3, model.ScheduledInstallmentStatus, now)
	fourth := monthlyTestInstallment(4, model.ScheduledInstallmentStatus, now)
	all := []model.Installment{first, second, third, fourth}
	skip := map[model.InstallmentID]struct{}{third.ID: {}}
	if err := requireConsecutiveInstallments(skip, all); err == nil {
		t.Fatal("later installment skipped unpaid second installment")
	}

	valid := map[model.InstallmentID]struct{}{second.ID: {}, third.ID: {}}
	if err := requireConsecutiveInstallments(valid, all); err != nil {
		t.Fatal(err)
	}
}

// A one-item batch is valid only when it covers the customer's required
// overdue debt and does not skip an earlier unpaid installment.
func TestRepaymentSelectionAllowsOneEligibleInstallment(t *testing.T) {
	now := time.Date(2026, time.November, 6, 12, 0, 0, 0, time.UTC)
	paid := monthlyTestInstallment(1, model.PaidInstallmentStatus, now.Add(-48*time.Hour))
	overdue := monthlyTestInstallment(2, model.OverdueInstallmentStatus, now.Add(-24*time.Hour))
	future := monthlyTestInstallment(3, model.ScheduledInstallmentStatus, now.Add(24*time.Hour))
	selected := map[model.InstallmentID]struct{}{overdue.ID: {}}

	if err := requireAllOverdueInstallments(selected, []model.Installment{overdue}, now, time.UTC); err != nil {
		t.Fatal(err)
	}

	if err := requireConsecutiveInstallments(selected, []model.Installment{paid, overdue, future}); err != nil {
		t.Fatal(err)
	}
}

func TestSingleCollectionPreservesPriorityInsteadOfBatchOverdueSweep(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	firstContract, secondContract := model.ContractID(uuid.New()), model.ContractID(uuid.New())
	first := monthlyTestInstallment(1, model.OverdueInstallmentStatus, now.Add(-48*time.Hour))
	first.ContractID = &firstContract
	second := monthlyTestInstallment(1, model.OverdueInstallmentStatus, now.Add(-24*time.Hour))
	second.ContractID = &secondContract
	candidates := []model.Installment{second, first}
	chosen := map[model.InstallmentID]struct{}{first.ID: {}}

	require.NoError(t, repaymentselection.RequireSinglePriorityInstallment(chosen, candidates, now))
	require.Error(t, requireAllOverdueInstallments(chosen, candidates, now, time.UTC))
	require.Error(t, repaymentselection.RequireSinglePriorityInstallment(map[model.InstallmentID]struct{}{second.ID: {}}, candidates, now))
	chosen[second.ID] = struct{}{}
	require.NoError(t, requireAllOverdueInstallments(chosen, candidates, now, time.UTC))
	require.Error(t, repaymentselection.RequireSinglePriorityInstallment(chosen, candidates, now))
}

func TestSingleCollectionReplayBindsContractChannelAndMode(t *testing.T) {
	t.Parallel()

	contract, installment := model.ContractID(uuid.New()), model.InstallmentID(uuid.New())
	selection := []model.InstallmentID{installment}
	channel := model.GatewayPaymentChannel
	plan := collectionpayment.Plan{SinglePaymentChannel: &channel, Items: []collectionpayment.Item{{ContractID: contract, InstallmentID: installment}}}
	require.True(t, sameCollectionRequest(plan, selection, &singlePaymentSelection{contractID: contract, channel: channel}))
	require.False(t, sameCollectionRequest(plan, selection, nil))
	require.False(t, sameCollectionRequest(plan, selection, &singlePaymentSelection{contractID: model.ContractID(uuid.New()), channel: channel}))
	require.False(t, sameCollectionRequest(plan, selection, &singlePaymentSelection{contractID: contract, channel: model.WalletPaymentChannel}))
	plan.SinglePaymentChannel = nil
	require.True(t, sameCollectionRequest(plan, selection, nil))
	require.False(t, sameCollectionRequest(plan, selection, &singlePaymentSelection{contractID: contract, channel: channel}))
}
