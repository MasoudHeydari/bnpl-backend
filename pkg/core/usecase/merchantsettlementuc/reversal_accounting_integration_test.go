//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const commissionZero = `{"default_rate_bps":0,"channel_rates":{},"currency":"IRR"}`

type reversalFixture struct {
	f        *pgSettlementFixture
	uc       *UseCase
	contract model.Contract
	worker   *SettlementLifecycle
	peer     *observedDispatchPeer
}

func newReversalFixture(t *testing.T, commission, schedule string) *reversalFixture {
	t.Helper()
	f := newPGSettlementFixtureWithPolicies(t, commission, schedule)
	uc := f.useCase(t, "reversal-worker", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	seedRefundWorkerEntitlement(t, f, contract)
	peer := &observedDispatchPeer{pointTestPeer: pointTestPeer{lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}}}}
	peer.inspect = func(in extmerchantsettlement.SettlementCommand) {
		accepted := fakePayoutAcceptance(in.RequestID)
		at := f.clock.Now()
		peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutRequested, ChangedAt: &at}
	}
	worker, err := NewSettlementLifecycle(f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New(), f.clock, peer, "test-provider")
	require.NoError(t, err)
	return &reversalFixture{f: f, uc: uc, contract: contract, worker: worker, peer: peer}
}

func (r *reversalFixture) send(t *testing.T, i int) {
	t.Helper()
	row := r.f.installments(t, r.contract.ID)[i]
	r.f.clock.Set(row.DueAt.Add(time.Hour))
	result, err := r.uc.ProcessDue(r.f.ctx, r.worker)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)
}

func (r *reversalFixture) observe(t *testing.T, i int, status extmerchantsettlement.PayoutStatus, at time.Time) ProcessResult {
	t.Helper()
	row := r.f.installments(t, r.contract.ID)[i]
	accepted := acceptanceFromInstallment(row)
	r.peer.observation = extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: status, ChangedAt: &at}
	if at.After(r.f.clock.Now()) {
		r.f.clock.Set(at)
	}
	var result ProcessResult
	require.NoError(t, r.uc.reconcileSharedPayout(r.f.ctx, r.worker, row, &result))
	return result
}

func TestPostgreSQLSettlement_ReversalBeforeRefundUsesEffectivePaid(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	before := r.f.installments(t, r.contract.ID)[0]
	r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
	refund, err := r.uc.AdjustForRefund(r.f.ctx, AdjustForRefundInput{ContractID: r.contract.ID, RemainingGrossAmountMinor: 80_000_000, AdjustmentKey: "reversal-test-refund"})
	require.NoError(t, err)
	require.Zero(t, refund.PaidAmountMinor)
	require.Zero(t, refund.RecoverableAmountMinor)
	require.Zero(t, refund.RecoverableDeltaAmountMinor)
	require.EqualValues(t, 80_000_000, refund.RevisedNetAmountMinor)
	after := r.f.installments(t, r.contract.ID)[0]
	require.Equal(t, before.SucceededAt, after.SucceededAt)
	require.Equal(t, before.AmountMinor, after.AmountMinor)
	require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
	require.Empty(t, r.f.client.adjusts)
	require.Len(t, r.peer.requests, 1)
}

func (r *reversalFixture) read(t *testing.T) SettlementPlanView {
	t.Helper()
	reader, err := NewReader(r.f.pool, merchantcommissionrp.New(), merchantsettlementplanrp.New(), merchantsettlementinstallmentrp.New(), merchantsettlementadjustmentrp.New(), contractrp.New(), merchantprofilerp.New())
	require.NoError(t, err)
	view, err := reader.GetSettlementPlanByContractID(r.f.ctx, r.contract.ID)
	require.NoError(t, err)
	return view
}

func (r *reversalFixture) refund(t *testing.T, remaining uint64) AdjustForRefundOutput {
	t.Helper()
	out, err := r.uc.AdjustForRefund(r.f.ctx, AdjustForRefundInput{ContractID: r.contract.ID, RemainingGrossAmountMinor: remaining, AdjustmentKey: uuid.NewString()})
	require.NoError(t, err)
	return out
}

func (r *reversalFixture) assertPosition(t *testing.T, historical, paid, reversed, allocated, scheduled, outstanding, recoverable, recovered uint64) {
	t.Helper()
	p := r.read(t).Payout
	require.Equal(t, historical, p.HistoricalPaidAmountMinor)
	require.Equal(t, paid, p.AuthoritativelyPaidAmountMinor)
	require.Equal(t, reversed, p.ReversedAmountMinor)
	require.Equal(t, allocated, p.AllocatedAmountMinor)
	require.Equal(t, scheduled, p.ScheduledAmountMinor)
	require.Equal(t, outstanding, p.OutstandingMerchantObligationAmountMinor)
	require.Equal(t, recoverable, p.EffectiveRecoverableAmountMinor)
	require.Equal(t, recovered, p.AlreadyRecoveredAmountMinor)
	require.Equal(t, outstanding-min(outstanding, scheduled), p.ResidualPayableAmountMinor)
	require.Len(t, r.peer.requests, 1)
}

func TestPostgreSQLSettlement_ReversalRefundOrderings(t *testing.T) {
	for _, tc := range []struct {
		name        string
		refundFirst bool
		remaining   uint64
	}{
		{"reverse_then_partial", false, 80_000_000},
		{"reverse_then_full", false, 0},
		{"partial_then_reverse", true, 80_000_000},
		{"full_then_reverse", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReversalFixture(t, commissionZero, settlementAzarFifth)
			r.send(t, 0)
			r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
			r.assertPosition(t, 100_000_000, 100_000_000, 0, 100_000_000, 0, 0, 0, 0)
			if tc.refundFirst {
				out := r.refund(t, tc.remaining)
				require.Equal(t, 100_000_000-tc.remaining, out.RecoverableDeltaAmountMinor)
			}

			reversedAt := r.f.clock.Now().Add(time.Minute)
			require.Equal(t, ProcessResult{Reversed: 1}, r.observe(t, 0, extmerchantsettlement.PayoutReversed, reversedAt))
			require.Equal(t, ProcessResult{}, r.observe(t, 0, extmerchantsettlement.PayoutReversed, reversedAt))
			require.Equal(t, ProcessResult{}, r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, reversedAt.Add(-time.Minute)))
			if !tc.refundFirst {
				out := r.refund(t, tc.remaining)
				require.Zero(t, out.PaidAmountMinor)
				require.Zero(t, out.RecoverableDeltaAmountMinor)
			}

			r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, tc.remaining, 0, 0)
			require.Zero(t, r.read(t).Payout.UnallocatedAmountMinor)
			require.Equal(t, model.CompletedMerchantSettlementPlanStatus, r.read(t).Plan.Status, "completed remains historical")
			restarted := r.f.useCase(t, "after-restart", r.f.client)
			require.NoError(t, restarted.ProcessRecoveries(r.f.ctx))
			require.Empty(t, r.f.client.adjusts)
			if tc.refundFirst {
				summary := recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID)
				require.Equal(t, model.MerchantRecoveryManualReview, summary.Latest.State)
				require.Nil(t, summary.Latest.DispatchAuthorizedAt)
				require.Equal(t, 100_000_000-tc.remaining, summary.Latest.RecoveryDeltaAmountMinor)
			}
		})
	}
}

const reversalSixtyForty = `{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":6000},{"month_offset":2,"day_of_month":5,"share_bps":4000}],"business_day_adjustment":"none"}`

func TestPostgreSQLSettlement_ReversalKeepsLaterShareAndCommissionRounding(t *testing.T) {
	r := newReversalFixture(t, commissionZero, reversalSixtyForty)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
	r.refund(t, 80_000_000)
	r.assertPosition(t, 60_000_000, 0, 60_000_000, 60_000_000, 40_000_000, 80_000_000, 0, 0)
	require.EqualValues(t, 40_000_000, r.f.installments(t, r.contract.ID)[1].AmountMinor)
	r.refund(t, 30_000_000)
	r.assertPosition(t, 60_000_000, 0, 60_000_000, 60_000_000, 30_000_000, 30_000_000, 0, 0)
	r.send(t, 1)
	r.observe(t, 1, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	view := r.read(t)
	require.EqualValues(t, 30_000_000, view.Payout.AuthoritativelyPaidAmountMinor)
	require.Zero(t, view.Payout.OutstandingMerchantObligationAmountMinor)
	require.EqualValues(t, 90_000_000, view.Payout.AllocatedAmountMinor)
	require.Len(t, r.peer.requests, 2)

	r2 := newReversalFixture(t, commissionThreePercent, settlementAzarFifth)
	r2.send(t, 0)
	r2.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r2.f.clock.Now().Add(time.Minute))
	r2.observe(t, 0, extmerchantsettlement.PayoutReversed, r2.f.clock.Now().Add(time.Minute))
	out := r2.refund(t, 80_000_017)
	require.EqualValues(t, 2_400_001, out.RevisedCommissionAmountMinor)
	require.EqualValues(t, 77_600_016, out.RevisedNetAmountMinor)
	r2.assertPosition(t, 97_000_000, 0, 97_000_000, 97_000_000, 0, 77_600_016, 0, 0)
}

func TestPostgreSQLSettlement_ReversalFirstObservationAndConflictingInstant(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
	r.assertPosition(t, 0, 0, 100_000_000, 100_000_000, 0, 100_000_000, 0, 0)
	require.Nil(t, r.f.installments(t, r.contract.ID)[0].SucceededAt)
	r.refund(t, 80_000_000)
	r.assertPosition(t, 0, 0, 100_000_000, 100_000_000, 0, 80_000_000, 0, 0)

	r2 := newReversalFixture(t, commissionZero, settlementAzarFifth)
	r2.send(t, 0)
	at := r2.f.clock.Now().Add(time.Minute)
	r2.observe(t, 0, extmerchantsettlement.PayoutSucceeded, at)
	r2.refund(t, 80_000_000)
	r2.observe(t, 0, extmerchantsettlement.PayoutReversed, at)
	require.True(t, r2.f.installments(t, r2.contract.ID)[0].PayoutStatusConflict)
	r2.assertPosition(t, 100_000_000, 100_000_000, 0, 100_000_000, 0, 0, 20_000_000, 0)
	require.NoError(t, r2.uc.ProcessRecoveries(r2.f.ctx))
	require.Empty(t, r2.f.client.adjusts)
}

func (r *reversalFixture) cancel(t *testing.T) {
	t.Helper()
	r.f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key=$2,cancellation_reason='customer_requested',cancellation_request_fingerprint=$3,cancellation_requested_at=now(),cancellation_financial_core_idempotency_key=$4,cancellation_tenant_id=$5,cancellation_context_id=$6 WHERE id=$1`, r.contract.ID, uuid.NewString(), strings.Repeat("a", 64), uuid.NewString(), uuid.New(), uuid.New())
	require.NoError(t, r.f.pool.Conn(r.f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			c := contractrp.New().Tx(tx)
			_, err := c.LockByID(ctx, r.contract.ID)
			if err != nil {
				return err
			}
			out, err := r.uc.CancelForContractTx(ctx, tx, r.contract.ID)
			require.False(t, out.Blocked)
			return err
		})
	}))
}

func TestPostgreSQLSettlement_ReversalCancellationOrderings(t *testing.T) {
	for _, mode := range []string{"before_cancel", "after_cancel", "late_success"} {
		t.Run(mode, func(t *testing.T) {
			r := newReversalFixture(t, commissionZero, settlementAzarFifth)
			r.send(t, 0)
			if mode == "late_success" {
				r.cancel(t)
			}
			r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
			if mode == "after_cancel" {
				r.cancel(t)
			}
			r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
			if mode == "before_cancel" {
				r.cancel(t)
			}
			require.Zero(t, r.f.plan(t, r.contract.ID).RecoverableAmountMinor)
			require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
			require.Empty(t, r.f.client.adjusts)
			require.Len(t, r.peer.requests, 1)
		})
	}
}

func TestPostgreSQLSettlement_ReversalFencesClaimedRecovery(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	out := r.refund(t, 80_000_000)
	require.EqualValues(t, 20_000_000, out.RecoverableDeltaAmountMinor)
	var jobs []model.MerchantSettlementAdjustment
	require.NoError(t, r.f.pool.Conn(r.f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := merchantsettlementadjustmentrp.New().Tx(tx)
			var err error
			jobs, err = q.ClaimRecoveries(ctx, repo.ClaimMerchantRecoveries{Now: r.f.clock.Now(), LeaseUntil: r.f.clock.Now().Add(time.Hour), Limit: 1})
			return err
		})
	}))
	require.Len(t, jobs, 1)
	r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
	authorized, err := r.uc.authorizeRecovery(r.f.ctx, jobs[0])
	require.NoError(t, err)
	require.False(t, authorized)
	r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 80_000_000, 0, 0)
	summary := recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID)
	require.Zero(t, summary.RequestedAmountMinor)
	require.Equal(t, model.MerchantRecoveryManualReview, summary.Latest.State)
	require.Nil(t, summary.Latest.DispatchAuthorizedAt)
	require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
	require.Empty(t, r.f.client.adjusts)
}

func TestPostgreSQLSettlement_ReversalPreservesAuthorizedRecoveryEvidence(t *testing.T) {
	for _, mode := range []string{"ambiguous", "accepted", "succeeded"} {
		t.Run(mode, func(t *testing.T) {
			r := newReversalFixture(t, commissionZero, settlementAzarFifth)
			r.send(t, 0)
			r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
			r.refund(t, 80_000_000)
			status := &recoveryStatusStub{}
			var command extmerchantsettlement.AdjustInput
			client := &recordingAdjustClient{Client: r.f.client, adjust: func(in extmerchantsettlement.AdjustInput) (extmerchantsettlement.AdjustResult, error) {
				command = in
				if mode == "ambiguous" {
					return extmerchantsettlement.AdjustResult{}, context.DeadlineExceeded
				}
				return extmerchantsettlement.AdjustResult{Accepted: true, AdjustmentID: "recovery-authorized"}, nil
			}}
			r.uc = r.f.useCaseWithRecovery(t, "recovery", client, status)
			require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
			summary := recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID)
			require.EqualValues(t, 20_000_000, summary.RequestedAmountMinor)
			require.NotNil(t, summary.Latest.DispatchAuthorizedAt)
			status.result = extmerchantsettlement.GetRecoveryStatusResult{
				Status: extmerchantsettlement.StatusSucceeded, AdjustmentID: "recovery-authorized",
				IdempotencyKey: command.IdempotencyKey, SourceType: command.SourceType, SourceID: command.SourceID,
				ExternalMerchantID: command.ExternalMerchantID, MerchantEntitlementID: command.MerchantEntitlementID, Currency: command.Currency,
				RecoverableAmountMinor: command.RecoverableAmountMinor, ResultRef: "recovery-authoritative-result", OccurredAt: r.f.clock.Now(),
			}
			if mode == "succeeded" {
				r.f.clock.Set(r.f.clock.Now().Add(time.Hour))
				require.NoError(t, r.uc.ReconcileRecoveries(r.f.ctx))
				require.EqualValues(t, 20_000_000, recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID).SucceededAmountMinor)
			}
			require.Equal(t, ProcessResult{Reversed: 1}, r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute)))
			summary = recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID)
			require.EqualValues(t, 20_000_000, summary.RequestedAmountMinor)
			require.NotNil(t, summary.Latest.DispatchAuthorizedAt)
			require.Zero(t, summary.OutstandingAmountMinor, "no remaining overpayment after reversal")
			if mode != "succeeded" {
				r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 80_000_000, 0, 0)
				require.Contains(t, []model.MerchantRecoveryState{model.MerchantRecoveryAccepted, model.MerchantRecoveryUnresolved}, summary.Latest.State)
				r.f.clock.Set(r.f.clock.Now().Add(time.Hour))
				restarted := r.f.useCaseWithRecovery(t, "recovery-after-restart", client, status)
				require.NoError(t, restarted.ReconcileRecoveries(r.f.ctx))
			}

			r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 100_000_000, 0, 20_000_000)
			summary = recoverySummary(t, r.f, r.f.plan(t, r.contract.ID).ID)
			require.Equal(t, model.MerchantRecoverySucceeded, summary.Latest.State)
			require.NotNil(t, summary.Latest.AuthoritativeResultRef)
			require.Len(t, client.keys, 1)
		})
	}
}

func TestPostgreSQLSettlement_ReversalRefundConcurrentConservesMoney(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	row := r.f.installments(t, r.contract.ID)[0]
	accepted := acceptanceFromInstallment(row)
	at := r.f.clock.Now().Add(time.Minute)
	r.f.clock.Set(at)
	reversed := extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutReversed, ChangedAt: &at}
	start := make(chan struct{})
	done := make(chan error, 2)
	var reversalResult ProcessResult
	go func() {
		<-start
		done <- r.uc.applySharedPayoutObservation(
			r.f.ctx,
			r.worker,
			row,
			accepted,
			reversed,
			&reversalResult,
		)
	}()
	go func() {
		<-start
		_, err := r.uc.AdjustForRefund(r.f.ctx, AdjustForRefundInput{ContractID: r.contract.ID, RemainingGrossAmountMinor: 80_000_000, AdjustmentKey: "concurrent-reversal-refund"})
		done <- err
	}()
	close(start)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	require.Equal(t, ProcessResult{Reversed: 1}, reversalResult)
	r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 80_000_000, 0, 0)
	require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
	require.Empty(t, r.f.client.adjusts)
}

func TestPostgreSQLSettlement_ReversalSQLRejectsUnjustifiedShrinkAndCompletion(t *testing.T) {
	r := newReversalFixture(t, commissionZero, reversalSixtyForty)
	r.send(t, 0)
	r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
	r.observe(t, 0, extmerchantsettlement.PayoutReversed, r.f.clock.Now().Add(time.Minute))
	r.refund(t, 80_000_000)
	rows := r.f.installments(t, r.contract.ID)
	_, err := r.f.pool.Pool.Exec(r.f.ctx, `UPDATE merchant_settlement_installments SET amount_minor=amount_minor-1,status='adjusted' WHERE id=$1`, rows[1].ID)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code)
	require.Equal(t, "verify_merchant_settlement_installment_totals", pgErr.ConstraintName)
	_, err = r.f.pool.Pool.Exec(r.f.ctx, `UPDATE merchant_settlement_plans SET status='completed' WHERE id=$1`, r.f.plan(t, r.contract.ID).ID)
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code)
	require.EqualValues(t, 40_000_000, r.f.installments(t, r.contract.ID)[1].AmountMinor)
}

func TestPostgreSQLSettlement_ReversalCancellationAndRecoveryClaimRace(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		r := newReversalFixture(t, commissionZero, settlementAzarFifth)
		r.send(t, 0)
		r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
		// Model an authoritative cancellation acceptance while a separate
		// worker is about to record the reversal of its prior payout.
		r.f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key=$2,cancellation_reason='customer_requested',cancellation_request_fingerprint=$3,cancellation_requested_at=now(),cancellation_financial_core_idempotency_key=$4,cancellation_tenant_id=$5,cancellation_context_id=$6 WHERE id=$1`,
			r.contract.ID, uuid.NewString(), strings.Repeat("a", 64), uuid.NewString(), uuid.New(), uuid.New())
		row := r.f.installments(t, r.contract.ID)[0]
		accepted := acceptanceFromInstallment(row)
		at := r.f.clock.Now().Add(time.Minute)
		r.f.clock.Set(at)
		observation := extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutReversed, ChangedAt: &at}
		start := make(chan struct{})
		done := make(chan error, 2)
		go func() {
			<-start
			var result ProcessResult
			done <- r.uc.applySharedPayoutObservation(r.f.ctx, r.worker, row, accepted, observation, &result)
		}()
		go func() {
			<-start
			done <- r.f.pool.Conn(r.f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					contractQ := contractrp.New().Tx(tx)
					if _, err := contractQ.LockByID(ctx, r.contract.ID); err != nil {
						return err
					}

					_, err := r.uc.CancelForContractTx(ctx, tx, r.contract.ID)
					return err
				})
			})
		}()
		close(start)
		require.NoError(t, <-done)
		require.NoError(t, <-done)
		r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 0, 0, 0)
		require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
		require.Empty(t, r.f.client.adjusts)
	})
	t.Run("claim", func(t *testing.T) {
		r := newReversalFixture(t, commissionZero, settlementAzarFifth)
		r.send(t, 0)
		r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, r.f.clock.Now().Add(time.Minute))
		r.refund(t, 80_000_000)
		row := r.f.installments(t, r.contract.ID)[0]
		accepted := acceptanceFromInstallment(row)
		at := r.f.clock.Now().Add(time.Minute)
		r.f.clock.Set(at)
		observation := extmerchantsettlement.PayoutStatusObservation{PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: extmerchantsettlement.PayoutReversed, ChangedAt: &at}
		start := make(chan struct{})
		done := make(chan error, 2)
		var jobs []model.MerchantSettlementAdjustment
		go func() {
			<-start
			var result ProcessResult
			done <- r.uc.applySharedPayoutObservation(r.f.ctx, r.worker, row, accepted, observation, &result)
		}()
		go func() {
			<-start
			done <- r.f.pool.Conn(r.f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := merchantsettlementadjustmentrp.New().Tx(tx)
					var err error
					jobs, err = q.ClaimRecoveries(ctx, repo.ClaimMerchantRecoveries{Now: at, LeaseUntil: at.Add(time.Hour), Limit: 1})
					return err
				})
			})
		}()
		close(start)
		require.NoError(t, <-done)
		require.NoError(t, <-done)
		for _, job := range jobs {
			allowed, err := r.uc.authorizeRecovery(r.f.ctx, job)
			require.NoError(t, err)
			require.False(t, allowed)
		}
		r.assertPosition(t, 100_000_000, 0, 100_000_000, 100_000_000, 0, 80_000_000, 0, 0)
		require.NoError(t, r.uc.ProcessRecoveries(r.f.ctx))
		require.Empty(t, r.f.client.adjusts)
	})
}
