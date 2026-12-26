//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLAuthoritativeRefundFencesNewPayoutAndProcessesInOrder(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "refund-first-worker", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)

	var merchant model.MerchantProfile
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantQ := merchantprofilerp.New().Conn(conn)
		var err error
		merchant, err = merchantQ.GetByID(ctx, contract.MerchantProfileID)

		return err
	}))

	due := f.installments(t, contract.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))
	first := model.AuthoritativeMerchantRefund{
		EventID: "pg-event-refund-1", RefundID: "pg-refund-1", ContractID: contract.ID, Revision: 1,
		Currency: contract.Currency, ExternalMerchantID: merchant.ExternalMerchantID, FinancialRefundRef: "pg-fc-refund-1",
		RemainingGrossAmountMinor: 80_000_000, OccurredAt: f.clock.Now(), ReasonCode: "return", CorrelationID: "pg-correlation-1",
	}
	second := first
	second.EventID, second.RefundID, second.FinancialRefundRef = "pg-event-refund-2", "pg-refund-2", "pg-fc-refund-2"
	second.Revision = 2
	second.RemainingGrossAmountMinor = 60_000_000

	require.NoError(t, uc.AcceptAuthoritativeRefund(f.ctx, second))
	require.NoError(t, uc.ProcessAuthoritativeRefunds(f.ctx))
	out, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, out.Claimed, "an unapplied authoritative refund fences new settlement claims")
	require.Empty(t, f.client.executeKeys())

	restarted := f.useCase(t, "refund-restarted-worker", f.client)
	require.NoError(t, restarted.AcceptAuthoritativeRefund(f.ctx, first))
	require.NoError(t, restarted.AcceptAuthoritativeRefund(f.ctx, first))
	conflict := first
	conflict.ReasonCode = "not_the_original_reason"
	require.True(t, cerr.IsCode(restarted.AcceptAuthoritativeRefund(f.ctx, conflict), cerr.CodeIdempotencyConflict))
	require.NoError(t, restarted.ProcessAuthoritativeRefunds(f.ctx))
	require.NoError(t, restarted.ProcessAuthoritativeRefunds(f.ctx))

	plan := f.plan(t, contract.ID)
	var summary model.MerchantSettlementAdjustmentSummary
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			adjustmentQ := merchantsettlementadjustmentrp.New().Tx(tx)
			var err error
			summary, err = adjustmentQ.SummaryByPlanID(ctx, plan.ID)

			return err
		})
	}))
	require.NotNil(t, summary.Latest)
	require.Equal(t, second.RefundID, summary.Latest.CommandKey)
	require.Equal(t, uint64(60_000_000), summary.Latest.RevisedGrossAmountMinor)
	require.Zero(t, summary.OutstandingAmountMinor)
	require.NoError(t, restarted.ProcessRecoveries(f.ctx))
	require.Empty(t, f.client.adjusts, "a refund before payout creates no recovery")

	out, err = restarted.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Positive(t, out.Claimed, "pending refund fence releases after applying both revisions")
}
