package contractcancellation

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestFinancingCancellationRequiresExactCommittedEffects(t *testing.T) {
	t.Parallel()
	for _, upfront := range []uint64{0, 1000000} {
		t.Run(map[bool]string{true: "with-upfront", false: "zero-upfront"}[upfront > 0], func(t *testing.T) {
			command := FinancingCancellationCommand{
				SourceType: "bnpl_contract_cancellation", SourceID: uuid.NewString(), SourceVersion: 1,
				MerchantEntitlementID: uuid.NewString(),
				Expected:              ExpectedCancellationEffects{Currency: model.IRRCurrency, PrincipalMinor: 4000000 - upfront, UpfrontRefundMinor: upfront},
			}
			receipt := FinancingCancellationReceipt{CancellationID: uuid.NewString(), MerchantEntitlementID: command.MerchantEntitlementID,
				CommittedAt: time.Now().UTC(), DebtAdjustment: CancellationDebtAdjustment{AdjustmentID: uuid.NewString(), Currency: model.IRRCurrency, PrincipalMinor: command.Expected.PrincipalMinor}}
			if upfront > 0 {
				receipt.WalletRefund = &CancellationWalletRefund{WalletPostingID: uuid.NewString(), Currency: model.IRRCurrency, RefundedMinor: upfront, WalletBalanceAfterMinor: upfront}
			}
			require.NoError(t, receipt.Validate(command))
			for _, change := range []func(*FinancingCancellationReceipt){
				func(r *FinancingCancellationReceipt) { r.CancellationID = "" },
				func(r *FinancingCancellationReceipt) { r.MerchantEntitlementID = uuid.NewString() },
				func(r *FinancingCancellationReceipt) { r.CommittedAt = time.Time{} },
				func(r *FinancingCancellationReceipt) { r.DebtAdjustment.AdjustmentID = "" },
				func(r *FinancingCancellationReceipt) { r.DebtAdjustment.PrincipalMinor-- },
				func(r *FinancingCancellationReceipt) { r.DebtAdjustment.Currency = model.USDCurrency },
				func(r *FinancingCancellationReceipt) {
					if upfront > 0 {
						r.WalletRefund = nil
					} else {
						r.WalletRefund = &CancellationWalletRefund{}
					}
				},
			} {
				changed := receipt
				change(&changed)
				require.Error(t, changed.Validate(command))
			}
			if upfront > 0 {
				wallet := *receipt.WalletRefund
				wallet.RefundedMinor--
				changed := receipt
				changed.WalletRefund = &wallet
				require.Error(t, changed.Validate(command))
				wallet.RefundedMinor = upfront
				wallet.Currency = model.USDCurrency
				require.Error(t, changed.Validate(command))
			}
		})
	}
}
