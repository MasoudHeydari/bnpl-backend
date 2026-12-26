package merchantsettlementuc

import (
	"encoding/json"
	"github.com/google/uuid"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/stretchr/testify/require"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func BenchmarkSettlementPayoutReadProjection(b *testing.B) {
	view := SettlementPlanView{
		Plan: model.MerchantSettlementPlan{
			NetSettlementAmountMinor: 1_200,
		},
		ContractStatus: model.ActiveContractStatus,
		Installments:   make([]model.MerchantSettlementInstallment, 12),
	}

	for i := range view.Installments {
		view.Installments[i] = model.MerchantSettlementInstallment{
			AmountMinor: 100,
			Status:      model.PendingMerchantSettlementInstallmentStatus,
		}
	}

	b.ReportAllocs()

	for b.Loop() {
		if got, err := view.payout(); err != nil || got.ScheduledAmountMinor != 1_200 {
			b.Fatal("unexpected scheduled amount")
		}
	}
}

func TestPayoutProjectionReversalPreservesHistoryAndOutstanding(t *testing.T) {
	at := time.Unix(1000, 123).UTC()
	evidence, err := json.Marshal(extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.New(), AllocationID: uuid.New(), Status: extmerchantsettlement.PayoutReversed, ChangedAt: &at})
	require.NoError(t, err)
	historical := at.Add(-time.Hour)
	row := model.MerchantSettlementInstallment{Status: model.SucceededMerchantSettlementInstallmentStatus, AmountMinor: 60, SucceededAt: &historical, PayoutStatusEvidence: evidence}
	view := SettlementPlanView{Plan: model.MerchantSettlementPlan{NetSettlementAmountMinor: 100}, ContractStatus: model.ActiveContractStatus, Installments: []model.MerchantSettlementInstallment{row, {Status: model.PendingMerchantSettlementInstallmentStatus, AmountMinor: 40}}}
	projected, err := view.payout()
	require.NoError(t, err)
	require.EqualValues(t, 60, projected.HistoricalPaidAmountMinor)
	require.EqualValues(t, 0, projected.AuthoritativelyPaidAmountMinor)
	require.EqualValues(t, 60, projected.ReversedAmountMinor)
	require.EqualValues(t, 60, projected.ResidualPayableAmountMinor)
	require.EqualValues(t, 40, projected.ScheduledAmountMinor)
	require.True(t, projected.NeedsReview)
	require.Equal(t, "reversed", CurrentInstallmentPayout(row).Status)
	require.Equal(t, at, *CurrentInstallmentPayout(row).ChangedAt)
	require.Equal(t, historical, *row.SucceededAt)
}
