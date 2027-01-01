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

// Test the approved example across contracts and products, including arbitrary
// same-day subsets and early repayment.
func TestRepaymentSelectionChronologicalBusinessDays(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)
	first := time.Date(2026, 12, 22, 0, 1, 0, 0, loc)
	a := monthlyTestInstallment(1, model.OverdueInstallmentStatus, first.UTC())
	b := monthlyTestInstallment(1, model.DueInstallmentStatus, first.Add(23*time.Hour))
	c := monthlyTestInstallment(1, model.ScheduledInstallmentStatus, first.AddDate(0, 1, 0))
	d := monthlyTestInstallment(2, model.ScheduledInstallmentStatus, first.AddDate(0, 2, 0))
	paid := monthlyTestInstallment(1, model.PaidInstallmentStatus, first.AddDate(0, 0, -1))
	debt := []model.Installment{d, b, paid, a, c}
	cases := []struct {
		name    string
		ids     []model.InstallmentID
		allowed bool
	}{
		{"A", []model.InstallmentID{a.ID}, true},
		{"B", []model.InstallmentID{b.ID}, true},
		{"A+B", []model.InstallmentID{a.ID, b.ID}, true},
		{"C", []model.InstallmentID{c.ID}, false},
		{"A+C", []model.InstallmentID{a.ID, c.ID}, false},
		{"B+C", []model.InstallmentID{b.ID, c.ID}, false},
		{"A+B+C", []model.InstallmentID{c.ID, b.ID, a.ID}, true},
		{"A+B+D", []model.InstallmentID{a.ID, b.ID, d.ID}, false},
		{"A+B+C+D", []model.InstallmentID{d.ID, a.ID, b.ID, c.ID}, true},
		{"paid", []model.InstallmentID{paid.ID}, false},
		{"unknown", []model.InstallmentID{model.InstallmentID(uuid.New())}, false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			selected := make(map[model.InstallmentID]struct{}, len(tc.ids))
			for _, id := range tc.ids {
				selected[id] = struct{}{}
			}
			err := repaymentselection.RequireChronologicalInstallments(selected, debt, loc)
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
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
