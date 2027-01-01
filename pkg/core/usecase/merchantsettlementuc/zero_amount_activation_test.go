package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestZeroValueSettlementSharesNeverBecomeFinancialTransfers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		rate model.RateBPS
		net  uint64
	}{
		{name: "100 percent commission", rate: 10000, net: 0},
		{name: "one minor unit across multiple shares", rate: 0, net: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t, settlementTwoMonths)
			h.contract.RequestedAmountMinor = 1

			terms, err := h.agreement.value.MerchantTerms()
			require.NoError(t, err)
			for i := range terms.Rows {
				if terms.Rows[i].Channel == h.contract.PurchaseChannel {
					terms.Rows[i].CommissionMinBPS = 0
					terms.Rows[i].CommissionMaxBPS = 10000
				}
			}

			raw, err := json.Marshal(terms)
			require.NoError(t, err)
			h.agreement.value.TermsSnapshot = raw

			h.policies.publish(
				"small-net",
				fmt.Sprintf(`{"default_rate_bps":%d,"channel_rates":{},"currency":"IRR"}`, tc.rate),
				settlementTwoMonths,
			)
			uc := h.useCase(defaultSettings("worker-a"))
			quote := h.activate(uc)
			require.True(t, quote.Assessed())
			require.Equal(t, tc.net, h.plan().NetSettlementAmountMinor)
			require.Len(t, h.installments(), 2)

			first := h.installments()[0]
			require.Zero(t, first.AmountMinor)
			require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, first.Status)
			require.JSONEq(t, `{"disposition":"zero_amount_no_transfer"}`, string(first.Metadata))
			require.Nil(t, first.SucceededAt)

			second := h.installments()[1]
			require.Equal(t, tc.net, second.AmountMinor)
			if tc.net == 0 {
				require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, second.Status)
				require.Equal(t, model.CompletedMerchantSettlementPlanStatus, h.plan().Status)
				require.JSONEq(t, `{"disposition":"zero_amount_no_transfer"}`, string(h.plan().Metadata))
			}

			h.clock.Set(second.DueAt)
			_, err = uc.processLegacyFixtureDue(ctx)
			require.NoError(t, err)
			if tc.net == 0 {
				require.Empty(t, h.client.executeKeys())
			} else {
				require.Len(t, h.client.executeKeys(), 1)
			}
		})
	}
}
