package merchantsettlementuc

import (
	"testing"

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
		if got := view.payout(); got.ScheduledAmountMinor != 1_200 {
			b.Fatal("unexpected scheduled amount")
		}
	}
}
