package customeraccountuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	coremock "github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestSummaryUsesGlobalPriorityAndFinancialRecognition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		charges bool
		pending bool
	}{
		{name: "principal recognized"}, {name: "aggregate includes fee", charges: true}, {name: "pending priority is retained", pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			customer := model.CustomerID(uuid.New())
			contract := model.ContractID(uuid.New())
			now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
			i := model.Installment{ID: model.InstallmentID(uuid.New()), ContractID: &contract, PrincipalAmountMinor: 100, TotalAmountMinor: 100, Currency: model.IRRCurrency, Status: model.DueInstallmentStatus, DueAt: now.Add(-24 * time.Hour)}
			iq := coremock.NewInstallmentQueryer(t)
			pq := coremock.NewPaymentAttemptQueryer(t)
			cq := coremock.NewInstallmentChargeQueryer(t)
			// The summary works across a customer with more than 200 obligations. It
			// consumes global repository candidates independently of any page contents.
			iq.EXPECT().CountUnpaidByCustomerID(ctx, customer).Return(1000, nil)
			iq.EXPECT().ListDueUnpaidByCustomerID(ctx, customer, now).Return([]model.Installment{i}, nil)
			iq.EXPECT().ListCollectionsObligationsByCustomerID(ctx, customer).Return([]repo.CollectionsObligation{{Installment: i}}, nil)
			var pending []model.InstallmentID
			if tc.pending {
				pending = []model.InstallmentID{i.ID}
			}
			pq.EXPECT().ListInstallmentIDsWithUnresolvedRepayment(ctx, customer, mock.Anything).Return(pending, nil)
			var charges []model.InstallmentCharge
			if tc.charges {
				charges = []model.InstallmentCharge{{ID: model.InstallmentChargeID(uuid.New()), InstallmentID: i.ID, ChargeType: model.BNPLFeeInstallmentChargeType, ChargeStatus: model.AppliedInstallmentChargeStatus, PayerType: model.CustomerInstallmentChargePayerType, AmountMinor: 20, Currency: model.IRRCurrency, RecipientType: model.PlatformInstallmentChargeRecipientType}}
			}
			cq.EXPECT().ListByInstallmentIDs(ctx, []model.InstallmentID{i.ID}).Return(charges, nil)
			got, _, err := buildRepaymentSummary(ctx, iq, pq, cq, customer, now, time.UTC, nil)
			require.NoError(t, err)
			require.Equal(t, 1000, got.UnpaidCount)
			require.NotNil(t, got.NextPayable)
			require.Len(t, got.NextPayableInstallments, 1)
			require.Equal(t, i.ID, got.NextPayable.InstallmentID)
			require.Equal(t, tc.pending, got.HasPendingPayment)
			require.True(t, got.NextPayable.PayableAmountKnown)
			if tc.charges {
				require.EqualValues(t, 120, got.NextPayable.PayableAmountMinor)
			} else {
				require.EqualValues(t, 100, got.NextPayable.PayableAmountMinor)
			}
		})
	}
}

func TestRepaymentSummaryShowsSameDayCandidatesAndDoesNotSkipPendingDebt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)
	customer := model.CustomerID(uuid.New())
	firstContract, secondContract := model.ContractID(uuid.New()), model.ContractID(uuid.New())
	day := time.Date(2026, 12, 22, 0, 10, 0, 0, loc)
	first := model.Installment{ID: model.InstallmentID(uuid.New()), ContractID: &firstContract, PrincipalAmountMinor: 100, TotalAmountMinor: 100, Currency: model.IRRCurrency, Status: model.DueInstallmentStatus, DueAt: day.UTC()}
	same := first
	same.ID, same.ContractID, same.DueAt = model.InstallmentID(uuid.New()), &secondContract, day.Add(20*time.Hour)
	later := same
	later.ID, later.DueAt = model.InstallmentID(uuid.New()), day.AddDate(0, 0, 1)
	now := day.AddDate(0, 0, 2)
	iq := coremock.NewInstallmentQueryer(t)
	pq := coremock.NewPaymentAttemptQueryer(t)
	cq := coremock.NewInstallmentChargeQueryer(t)
	iq.EXPECT().CountUnpaidByCustomerID(ctx, customer).Return(3, nil)
	iq.EXPECT().ListDueUnpaidByCustomerID(ctx, customer, now).Return([]model.Installment{first, same, later}, nil)
	iq.EXPECT().ListCollectionsObligationsByCustomerID(ctx, customer).Return([]repo.CollectionsObligation{{Installment: first, HasUnresolvedPayment: true}, {Installment: same}, {Installment: later}}, nil)
	pq.EXPECT().ListInstallmentIDsWithUnresolvedRepayment(ctx, customer, mock.Anything).Return([]model.InstallmentID{first.ID}, nil)
	cq.EXPECT().ListByInstallmentIDs(ctx, []model.InstallmentID{first.ID, same.ID, later.ID}).Return(nil, nil)
	summary, _, err := buildRepaymentSummary(ctx, iq, pq, cq, customer, now, loc, []model.InstallmentID{later.ID})
	require.NoError(t, err)
	require.Len(t, summary.NextPayableInstallments, 2)
	require.Equal(t, first.ID, summary.NextPayableInstallments[0].InstallmentID)
	require.Equal(t, "payment_pending", summary.NextPayableInstallments[0].PaymentBlockReason)
	require.Equal(t, same.ID, summary.NextPayable.InstallmentID)
	require.Empty(t, summary.NextPayable.PaymentBlockReason)
	require.True(t, summary.HasPendingPayment)
}
