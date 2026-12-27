//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/stretchr/testify/require"
)

type retryFairnessPeer struct {
	refundClaimPeer
	failing map[model.ExternalMerchantEntitlementID]bool
}

func (p *retryFairnessPeer) LookupSettlementPosition(ctx context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	if p.failing[id] {
		p.lookupCalls = append(p.lookupCalls, id)
		return extmerchantsettlement.PositionLookupResult{}, context.DeadlineExceeded
	}

	return p.refundClaimPeer.LookupSettlementPosition(ctx, id)
}

func TestSharedPreDispatchRetryFairnessPostgreSQL(t *testing.T) {
	testRetryFairness(t, 2, 5, 0, false)
}

func TestSharedPreDispatchRetryFairnessBatchSizesPostgreSQL(t *testing.T) {
	for _, tc := range []struct {
		batch, total      int
		interval          time.Duration
		multipleMerchants bool
	}{
		{1, 5, 0, false},
		{2, 5, 10 * time.Minute, true},
		{100, 200, 10 * time.Minute, true},
	} {
		t.Run(fmt.Sprintf("batch_%d", tc.batch), func(t *testing.T) {
			testRetryFairness(t, tc.batch, tc.total, tc.interval, tc.multipleMerchants)
		})
	}
}

func testRetryFairness(t *testing.T, batch, total int, interval time.Duration, multipleMerchants bool) {
	t.Helper()
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "retry-fairness", f.client)
	uc.settings.BatchSize = batch
	type candidate struct {
		contract model.Contract
		row      model.MerchantSettlementInstallment
	}
	rows := make([]candidate, 0, total)
	primaryMerchant, primaryAgreement := f.merchant, f.agreementID
	primaryOutlet, primaryTerminal := f.outlet, f.terminal
	var secondaryOutlet model.MerchantOutletID
	var secondaryTerminal model.MerchantTerminalID
	secondaryMerchant, secondaryAgreement := uuid.New(), uuid.New()
	if multipleMerchants {
		f.exec(t, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction) VALUES($1,$2,'settlement-retry-second','active','low',12,'IR')`, secondaryMerchant, uuid.New())
		f.exec(
			t,
			agreementfixture.InsertTypedMerchantAgreementSQL,
			secondaryMerchant,
			secondaryAgreement,
			string(fixtureSignedTerms(t, f.policies, f.activatedAt)),
		)
		secondaryOutlet, secondaryTerminal = f.seedMerchantPOS(t, secondaryMerchant)
	}

	for i := range total {
		if multipleMerchants && i%2 == 1 {
			f.merchant, f.agreementID = secondaryMerchant, secondaryAgreement
			f.outlet, f.terminal = secondaryOutlet, secondaryTerminal
		} else {
			f.merchant, f.agreementID = primaryMerchant, primaryAgreement
			f.outlet, f.terminal = primaryOutlet, primaryTerminal
		}

		contract := f.contract(t)
		f.activate(t, uc, contract)
		seedRefundWorkerEntitlement(t, f, contract)
		rows = append(rows, candidate{contract, f.installments(t, contract.ID)[0]})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].row.ID.String() < rows[j].row.ID.String() })
	f.clock.Set(rows[0].row.DueAt.Add(time.Hour))
	p := &retryFairnessPeer{
		refundClaimPeer: refundClaimPeer{observedAt: f.clock.Now(), pointTestPeer: pointTestPeer{
			lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}},
		}},
		failing: make(map[model.ExternalMerchantEntitlementID]bool, batch),
	}
	for _, row := range rows[:batch] {
		p.failing[*row.contract.FinancialMerchantEntitlementID] = true
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		p,
		"fixture-provider",
	)
	require.NoError(t, err)
	for run := 1; run <= (total+batch-1)/batch; run++ {
		before := len(p.lookupCalls)
		result, runErr := uc.ProcessDue(f.ctx, w)
		t.Logf("run=%d claimed=%d released=%d sent=%d lookups=%v error=%v", run, result.Claimed, result.Released, result.Sent, p.lookupCalls[before:], runErr)
		if interval != 0 {
			f.clock.Set(f.clock.Now().Add(interval))
		}
	}
	unsent := 0
	for i, row := range rows {
		persisted := f.installments(t, row.contract.ID)[0]
		t.Logf("installment=%s entitlement=%s status=%s generation=%d", persisted.ID, row.contract.FinancialMerchantEntitlementID, persisted.Status, persisted.ClaimGeneration)
		if i >= batch && persisted.Status != model.SentMerchantSettlementInstallmentStatus {
			unsent++
		}
	}
	t.Logf("lookups=%d activations=%d requests=%d healthy_remaining=%d", len(p.lookupCalls), len(p.positionCalls), len(p.requests), unsent)
	require.Zero(t, unsent, "old transient failures must not starve healthy rows")
	require.Len(t, p.requests, total-batch)
	require.Empty(t, p.positionCalls)
	// Every previously deferred row is still recoverable with the same
	// installment identity when the dependency is repaired.
	p.failing = map[model.ExternalMerchantEntitlementID]bool{}
	f.clock.Set(f.clock.Now().Add(time.Hour))
	// The reconciliation fake is read-only and can observe status at the
	// current simulated time. No additional write is permitted for old sends.
	p.observedAt = f.clock.Now()
	res, err := uc.ProcessDue(f.ctx, w)
	require.NoError(t, err)
	require.Equal(t, batch, res.Sent)
	require.Len(t, p.requests, total)
	for _, row := range rows[:batch] {
		persisted := f.installments(t, row.contract.ID)[0]
		require.Nil(t, persisted.NextDispatchAt)
		require.GreaterOrEqual(t, persisted.PreDispatchAttemptCount, int64(1))
	}

}

func TestSharedPreDispatchRetryFencingAndRollbackPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "retry-owner", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	original := f.installments(t, contract.ID)[0]
	policy := preDispatchRelease{retryReason: "pre_dispatch_retry_transient", countFailure: true}

	f.clock.Set(original.DueAt.Add(-time.Microsecond))
	rows, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	f.clock.Set(original.DueAt)
	rows, err = uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	first := rows[0]

	// Simulate process loss with the lease owned; a committed failure must
	// never become visible when the enclosing database transaction rolls back.
	rollback := errors.New("simulated transaction failure")
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			_, err := planQ.LockByID(ctx, first.PlanID)
			if err != nil {
				return err
			}

			installmentQ := uc.installment.Tx(tx)
			current, err := installmentQ.LockByID(ctx, first.ID)
			if err != nil {
				return err
			}

			if _, err = uc.releaseUndispatchedClaimWithPolicyTx(ctx, installmentQ, current, policy); err != nil {
				return err
			}

			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
	persisted := f.installments(t, contract.ID)[0]
	require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, persisted.Status)
	require.Zero(t, persisted.PreDispatchAttemptCount)
	require.Nil(t, persisted.NextDispatchAt)

	// A separate physical pool can reclaim only after the lease expires.
	otherPool, err := postgres.NewPool(f.ctx, f.pool.Pool.Config().Copy())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, otherPool.Close()) })
	other := *uc
	other.pool = otherPool
	f.clock.Set(*first.ClaimUntil)
	rows, err = other.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	current := rows[0]
	require.EqualValues(t, first.ClaimGeneration+1, current.ClaimGeneration)
	released, err := uc.releaseOwnedClaimWithPolicy(f.ctx, first, policy)
	require.NoError(t, err)
	require.False(t, released)

	// Two processes attempt release of the same generation. It can count
	// only once even when owner string is reused after process restart.
	type outcome struct {
		released bool
		err      error
	}
	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	done := make(chan outcome, 2)
	for _, worker := range []*UseCase{uc, &other} {
		go func(w *UseCase) {
			ready <- struct{}{}
			<-proceed
			released, err := w.releaseOwnedClaimWithPolicy(f.ctx, current, policy)
			done <- outcome{released, err}
		}(worker)
	}
	<-ready
	<-ready
	close(proceed)
	a, b := <-done, <-done
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.NotEqual(t, a.released, b.released)
	persisted = f.installments(t, contract.ID)[0]
	require.EqualValues(t, 1, persisted.PreDispatchAttemptCount)
	require.NotNil(t, persisted.NextDispatchAt)
	require.Equal(t, original.DueAt, persisted.DueAt)

	// Restart sees persisted schedule and both selectors reject early work.
	f.clock.Set(persisted.NextDispatchAt.Add(-time.Microsecond))
	rows, err = other.claimDue(f.ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoError(t, other.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := other.installment.Conn(conn)
		listed, err := installmentQ.ListDue(ctx, f.clock.Now(), 10)
		require.Empty(t, listed)
		return err
	}))
	f.clock.Set(*persisted.NextDispatchAt)
	require.NoError(t, other.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := other.installment.Conn(conn)
		listed, err := installmentQ.ListDue(ctx, f.clock.Now(), 10)
		require.Len(t, listed, 1)
		return err
	}))
	rows, err = other.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, rows[0].PreDispatchAttemptCount)
	require.Equal(t, persisted.NextDispatchAt, rows[0].NextDispatchAt)
}

func TestSharedPreDispatchShutdownReleasesUnstartedClaimsPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "shutdown", f.client)
	uc.settings.BatchSize = 3
	candidates := make([]model.Contract, 0, 3)
	for range 3 {
		c := f.contract(t)
		f.activate(t, uc, c)
		seedRefundWorkerEntitlement(t, f, c)
		candidates = append(candidates, c)
	}
	f.clock.Set(f.installments(t, candidates[0].ID)[0].DueAt.Add(time.Hour))
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()

	p := &refundClaimPeer{
		observedAt:    f.clock.Now(),
		pointTestPeer: pointTestPeer{lookupErr: context.Canceled},
		beforeLookup:  func(model.ExternalMerchantEntitlementID) { cancel() },
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		p,
		"fixture-provider",
	)
	require.NoError(t, err)
	result, err := uc.ProcessDue(ctx, w)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 3, result.Claimed)
	require.Equal(t, 3, result.Released)
	for _, c := range candidates {
		row := f.installments(t, c.ID)[0]
		require.Nil(t, row.ClaimOwner)
		require.Nil(t, row.NextDispatchAt)
		require.Zero(t, row.PreDispatchAttemptCount)
		requireNoPayoutJournal(t, f, row.ID)
	}
	require.Empty(t, p.positionCalls)
	require.Empty(t, p.requests)
}

func TestSharedPreDispatchDeferredFullRefundAndCancellationPostgreSQL(t *testing.T) {
	for _, cancelContract := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel_%t", cancelContract), func(t *testing.T) {
			f := newPGSettlementFixture(t, settlementAzarFifth)
			uc := f.useCase(t, "refund-during-backoff", f.client)
			c := f.contract(t)
			f.activate(t, uc, c)
			merchant := seedRefundWorkerEntitlement(t, f, c)
			original := f.installments(t, c.ID)[0]
			f.clock.Set(original.DueAt.Add(time.Hour))
			p := &retryBudgetPeer{pointTestPeer: pointTestPeer{lookupErr: context.DeadlineExceeded}}
			w, err := NewSettlementLifecycle(
				f.pool,
				commandreceiptrp.New(),
				financialcommandexecutionrp.New(),
				f.clock,
				p,
				"fixture-provider",
			)
			require.NoError(t, err)
			res, err := uc.ProcessDue(f.ctx, w)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.Equal(t, 1, res.Released)
			deferred := f.installments(t, c.ID)[0]
			require.NotNil(t, deferred.NextDispatchAt)
			require.EqualValues(t, 1, deferred.PreDispatchAttemptCount)
			if cancelContract {
				require.NoError(t, startRecoveryTestCancellation(t, f, uc, c.ID))
				var outcome CancelOutcome
				require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
					return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
						cq := uc.contract.Tx(tx)
						_, err := cq.LockByID(ctx, c.ID)
						if err != nil {
							return err
						}

						outcome, err = uc.CancelForContractTx(ctx, tx, c.ID)
						return err
					})
				}))
				require.False(t, outcome.Blocked)
			} else {
				require.NoError(t, uc.AcceptAuthoritativeRefund(f.ctx, preDispatchRefundEvent(f, c, merchant, 1, 0)))
				require.NoError(t, uc.ProcessAuthoritativeRefunds(f.ctx))
			}

			canceled := f.installments(t, c.ID)[0]
			require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, canceled.Status)
			require.EqualValues(t, 1, canceled.PreDispatchAttemptCount)
			require.Nil(t, canceled.NextDispatchAt)
			requireNoPayoutJournal(t, f, canceled.ID)
		})
	}
}

func TestSharedPreDispatchRetryNewHealthyArrivalsPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "continuous-healthy", f.client)
	uc.settings.BatchSize = 1
	bad := f.contract(t)
	f.activate(t, uc, bad)
	seedRefundWorkerEntitlement(t, f, bad)
	f.clock.Set(f.installments(t, bad.ID)[0].DueAt.Add(time.Hour))
	p := &retryFairnessPeer{
		refundClaimPeer: refundClaimPeer{
			observedAt:    f.clock.Now(),
			pointTestPeer: pointTestPeer{lookupResult: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2}}},
		},
		failing: map[model.ExternalMerchantEntitlementID]bool{*bad.FinancialMerchantEntitlementID: true},
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		p,
		"fixture-provider",
	)
	require.NoError(t, err)
	for range 5 {
		// At this instant the sole old row is due for another failing attempt.
		res, err := uc.ProcessDue(f.ctx, w)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 1, res.Released)
		old := f.installments(t, bad.ID)[0]
		require.NotNil(t, old.NextDispatchAt)

		healthy := f.contract(t)
		f.activate(t, uc, healthy)
		seedRefundWorkerEntitlement(t, f, healthy)
		// Run after the old row's retry instant: its effective eligibility, not
		// its old business due date, must determine its position in the queue.
		f.clock.Set(old.NextDispatchAt.Add(time.Minute))
		p.observedAt = f.clock.Now()
		res, err = uc.ProcessDue(f.ctx, w)
		require.NoError(t, err)
		require.Equal(t, 1, res.Sent)
		require.Equal(t, model.SentMerchantSettlementInstallmentStatus, f.installments(t, healthy.ID)[0].Status)
	}
	require.Len(t, p.requests, 5)
	require.Empty(t, p.positionCalls)
	require.EqualValues(t, 5, f.installments(t, bad.ID)[0].PreDispatchAttemptCount)
	requireNoPayoutJournal(t, f, f.installments(t, bad.ID)[0].ID)
}

func TestSharedPreDispatchRetryConcurrentRefundPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "concurrent-retry", f.client)
	refundUC := f.useCase(t, "concurrent-refund", f.client)
	c := f.contract(t)
	f.activate(t, uc, c)
	m := seedRefundWorkerEntitlement(t, f, c)
	original := f.installments(t, c.ID)[0]
	f.clock.Set(original.DueAt.Add(time.Hour))
	entered, proceed := make(chan struct{}), make(chan struct{})
	p := &refundClaimPeer{
		observedAt:    f.clock.Now(),
		pointTestPeer: pointTestPeer{lookupErr: context.DeadlineExceeded},
		beforeLookup:  func(model.ExternalMerchantEntitlementID) { close(entered); <-proceed },
	}
	w, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		p,
		"fixture-provider",
	)
	require.NoError(t, err)
	finished := make(chan error, 1)
	go func() {
		_, err := uc.ProcessDue(f.ctx, w)
		finished <- err
	}()
	<-entered
	err = refundUC.AcceptAuthoritativeRefund(f.ctx, preDispatchRefundEvent(f, c, m, 1, 80_000_000))
	close(proceed)
	require.NoError(t, err)
	require.ErrorIs(t, <-finished, context.DeadlineExceeded)
	require.NoError(t, refundUC.ProcessAuthoritativeRefunds(f.ctx))
	row := f.installments(t, c.ID)[0]
	require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, row.Status)
	require.EqualValues(t, 1, row.PreDispatchAttemptCount)
	require.NotNil(t, row.NextDispatchAt)
	require.EqualValues(t, 77_600_000, row.AmountMinor)
	requireNoPayoutJournal(t, f, row.ID)
}
