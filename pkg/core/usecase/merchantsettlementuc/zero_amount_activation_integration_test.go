//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLSettlement_ZeroAndOneMinorUnitActivation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rate  model.RateBPS
		gross uint64
		net   uint64
	}{
		{name: "fully commissioned", rate: 10000, gross: 100, net: 0},
		{name: "one minor unit", rate: 0, gross: 1, net: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commissionJSON := fmt.Sprintf(`{"default_rate_bps":%d,"channel_rates":{"online":0},"currency":"IRR"}`, tc.rate)
			f := newPGSettlementFixtureWithPolicies(t, commissionJSON, settlementTwoMonths)
			uc := f.useCase(t, "minor-units", f.client)
			contract := f.contractWithGross(t, tc.gross)
			quote := f.activationQuote(t, uc, contract)
			interrupted := errors.New("interruption before activation commit")

			err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					err := uc.RecordActivationTx(ctx, tx, quote, *contract.ActivatedAt)
					if err != nil {
						return err
					}

					return interrupted
				})
			})
			require.ErrorIs(t, err, interrupted)

			var plans int
			err = f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_settlement_plans WHERE contract_id=$1`, contract.ID).Scan(&plans)
			require.NoError(t, err)
			require.Zero(t, plans)

			f.activate(t, uc, contract)
			f.activate(t, uc, contract)
			plan := f.plan(t, contract.ID)
			rows := f.installments(t, contract.ID)
			require.Len(t, rows, 2)
			require.Equal(t, tc.net, plan.NetSettlementAmountMinor)
			require.Equal(t, tc.gross-tc.net, plan.CommissionAmountMinor)
			require.Equal(t, tc.net, rows[0].AmountMinor+rows[1].AmountMinor)
			require.Equal(t, 10000, rows[0].ShareBPS+rows[1].ShareBPS)
			require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, rows[0].Status)
			require.Nil(t, rows[0].SucceededAt)
			require.JSONEq(t, `{"disposition":"zero_amount_no_transfer"}`, string(rows[0].Metadata))

			var quoteCount, assessmentCount int
			err = f.pool.Pool.QueryRow(f.ctx,
				`SELECT (SELECT count(*) FROM merchant_commission_quotes WHERE contract_id=$1),
					(SELECT count(*) FROM merchant_commissions WHERE contract_id=$1)`, contract.ID,
			).Scan(&quoteCount, &assessmentCount)
			require.NoError(t, err)
			require.Equal(t, 1, quoteCount)
			require.Equal(t, 1, assessmentCount)

			f.clock.Set(rows[1].DueAt)
			_, err = uc.processLegacyFixtureDue(f.ctx)
			require.NoError(t, err)
			if tc.net == 0 {
				require.Equal(t, model.CompletedMerchantSettlementPlanStatus, plan.Status)
				require.JSONEq(t, `{"disposition":"zero_amount_no_transfer"}`, string(plan.Metadata))
				require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, rows[1].Status)
				require.Nil(t, rows[1].SucceededAt)
				require.Empty(t, f.client.executeKeys())
			} else {
				require.Equal(t, model.PendingMerchantSettlementPlanStatus, plan.Status)
				require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, rows[1].Status)
				require.Equal(t, uint64(1), rows[1].AmountMinor)
				require.Len(t, f.client.executeKeys(), 1)
			}
		})
	}
}
