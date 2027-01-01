//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// dispatchForOutcomeCounter deliberately leaves the accepted payout unobserved.
// This makes the initial authoritative FC status independent of the worker's ACK.
func dispatchForOutcomeCounter(t *testing.T, r *reversalFixture) model.MerchantSettlementInstallment {
	t.Helper()
	row := r.f.installments(t, r.contract.ID)[0]
	r.f.clock.Set(row.DueAt.Add(time.Hour))
	claimed, err := r.uc.claimDue(r.f.ctx)
	if err != nil {
		t.Fatal(err)
	}

	require.Len(t, claimed, 1)
	var dispatched ProcessResult
	require.NoError(t, r.uc.dispatchSharedClaim(r.f.ctx, r.worker, claimed[0], &dispatched))
	require.Equal(t, 1, dispatched.Sent)
	row = r.f.installments(t, r.contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Empty(t, row.PayoutStatusEvidence)
	return row
}

func testOutcomeObservation(row model.MerchantSettlementInstallment, status extmerchantsettlement.PayoutStatus, at *time.Time) extmerchantsettlement.PayoutStatusObservation {
	accepted := acceptanceFromInstallment(row)
	return extmerchantsettlement.PayoutStatusObservation{
		PayoutID: uuid.MustParse(accepted.PayoutID), AllocationID: uuid.MustParse(accepted.AllocationID), Status: status, ChangedAt: at,
	}
}

func TestPostgreSQLSettlement_PayoutOutcomeCountersFirstTerminal(t *testing.T) {
	for _, status := range []extmerchantsettlement.PayoutStatus{extmerchantsettlement.PayoutReversed, extmerchantsettlement.PayoutCancelled} {
		t.Run(string(status), func(t *testing.T) {
			r := newReversalFixture(t, commissionZero, settlementAzarFifth)
			row := dispatchForOutcomeCounter(t, r)
			at := r.f.clock.Now().Add(time.Minute)
			r.f.clock.Set(at)
			observation := testOutcomeObservation(row, status, &at)
			var result ProcessResult
			require.NoError(t, r.uc.applySharedPayoutObservation(
				r.f.ctx,
				r.worker,
				row,
				acceptanceFromInstallment(row),
				observation,
				&result,
			))
			require.Zero(t, result.Failed, "only the authoritative FAILED status counts as Failed")
			if status == extmerchantsettlement.PayoutReversed {
				require.Equal(t, ProcessResult{Reversed: 1}, result)
			} else {
				require.Equal(t, ProcessResult{Cancelled: 1}, result)
			}

			persisted := r.f.installments(t, r.contract.ID)[0]
			require.Equal(t, model.FailedMerchantSettlementInstallmentStatus, persisted.Status)
			require.Equal(t, string(status), CurrentInstallmentPayout(persisted).Status)
			require.Nil(t, persisted.SucceededAt)
			require.Len(t, r.peer.requests, 1)
		})
	}
}

func observeOutcomeCounter(t *testing.T, r *reversalFixture, status extmerchantsettlement.PayoutStatus, at *time.Time) ProcessResult {
	t.Helper()
	if at != nil && at.After(r.f.clock.Now()) {
		r.f.clock.Set(*at)
	}

	row := r.f.installments(t, r.contract.ID)[0]
	observation := testOutcomeObservation(row, status, at)
	var result ProcessResult
	require.NoError(t, r.uc.applySharedPayoutObservation(
		r.f.ctx,
		r.worker,
		row,
		acceptanceFromInstallment(row),
		observation,
		&result,
	))
	return result
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterTransitions(t *testing.T) {
	type step struct {
		status extmerchantsettlement.PayoutStatus
		minute int
		want   ProcessResult
		latest extmerchantsettlement.PayoutStatus
	}

	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"first_success", []step{{extmerchantsettlement.PayoutSucceeded, 1, ProcessResult{Succeeded: 1}, extmerchantsettlement.PayoutSucceeded}}},
		{"first_failure", []step{{extmerchantsettlement.PayoutFailed, 1, ProcessResult{Failed: 1}, extmerchantsettlement.PayoutFailed}}},
		{"request_processing_success", []step{
			{extmerchantsettlement.PayoutRequested, 1, ProcessResult{Requested: 1}, extmerchantsettlement.PayoutRequested},
			{extmerchantsettlement.PayoutRequested, 2, ProcessResult{}, extmerchantsettlement.PayoutRequested},
			{extmerchantsettlement.PayoutProcessing, 3, ProcessResult{Processing: 1}, extmerchantsettlement.PayoutProcessing},
			{extmerchantsettlement.PayoutProcessing, 4, ProcessResult{}, extmerchantsettlement.PayoutProcessing},
			{extmerchantsettlement.PayoutSucceeded, 5, ProcessResult{Succeeded: 1}, extmerchantsettlement.PayoutSucceeded},
		}},
		{"unknown_success", []step{
			{extmerchantsettlement.PayoutUnknown, 1, ProcessResult{Unknown: 1}, extmerchantsettlement.PayoutUnknown},
			{extmerchantsettlement.PayoutSucceeded, 2, ProcessResult{Succeeded: 1}, extmerchantsettlement.PayoutSucceeded},
		}},
		{"unknown_failure", []step{
			{extmerchantsettlement.PayoutUnknown, 1, ProcessResult{Unknown: 1}, extmerchantsettlement.PayoutUnknown},
			{extmerchantsettlement.PayoutFailed, 2, ProcessResult{Failed: 1}, extmerchantsettlement.PayoutFailed},
		}},
		{"success_reverse_duplicate_stale", []step{
			{extmerchantsettlement.PayoutSucceeded, 1, ProcessResult{Succeeded: 1}, extmerchantsettlement.PayoutSucceeded},
			{extmerchantsettlement.PayoutSucceeded, 1, ProcessResult{}, extmerchantsettlement.PayoutSucceeded},
			{extmerchantsettlement.PayoutSucceeded, 2, ProcessResult{}, extmerchantsettlement.PayoutSucceeded},
			{extmerchantsettlement.PayoutReversed, 3, ProcessResult{Reversed: 1}, extmerchantsettlement.PayoutReversed},
			{extmerchantsettlement.PayoutReversed, 3, ProcessResult{}, extmerchantsettlement.PayoutReversed},
			{extmerchantsettlement.PayoutReversed, 4, ProcessResult{}, extmerchantsettlement.PayoutReversed},
			{extmerchantsettlement.PayoutSucceeded, 2, ProcessResult{}, extmerchantsettlement.PayoutReversed},
		}},
		{"conflicting_instant", []step{
			{extmerchantsettlement.PayoutSucceeded, 1, ProcessResult{Succeeded: 1}, extmerchantsettlement.PayoutSucceeded},
			{extmerchantsettlement.PayoutReversed, 1, ProcessResult{Mismatched: 1, ManualReview: 1}, extmerchantsettlement.PayoutSucceeded},
			{extmerchantsettlement.PayoutReversed, 2, ProcessResult{Mismatched: 1, ManualReview: 1}, extmerchantsettlement.PayoutSucceeded},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReversalFixture(t, commissionZero, settlementAzarFifth)
			dispatchForOutcomeCounter(t, r)
			start := r.f.clock.Now()
			var historicalSuccess *time.Time
			for _, event := range tc.steps {
				at := start.Add(time.Duration(event.minute) * time.Minute)
				got := observeOutcomeCounter(t, r, event.status, &at)
				require.Equal(t, event.want, got, "status=%s minute=%d", event.status, event.minute)
				row := r.f.installments(t, r.contract.ID)[0]
				require.Equal(t, string(event.latest), CurrentInstallmentPayout(row).Status)
				if got.Mismatched > 0 {
					require.True(t, row.PayoutStatusConflict)
				}

				if row.SucceededAt != nil {
					if historicalSuccess == nil {
						historicalSuccess = row.SucceededAt
					}

					require.Equal(t, historicalSuccess, row.SucceededAt, "historical success instant must remain immutable")
				}

				require.Len(t, r.peer.requests, 1)
			}
		})
	}
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterUnorderedAndMismatched(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	dispatchForOutcomeCounter(t, r)
	require.Equal(t, ProcessResult{Unresolved: 1}, observeOutcomeCounter(t, r, extmerchantsettlement.PayoutSucceeded, nil))
	row := r.f.installments(t, r.contract.ID)[0]
	require.Empty(t, row.PayoutStatusEvidence)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	at := r.f.clock.Now().Add(time.Minute)
	r.f.clock.Set(at)
	observation := testOutcomeObservation(row, extmerchantsettlement.PayoutSucceeded, &at)
	observation.PayoutID = uuid.New()
	var result ProcessResult
	require.NoError(t, r.uc.applySharedPayoutObservation(
		r.f.ctx,
		r.worker,
		row,
		acceptanceFromInstallment(row),
		observation,
		&result,
	))
	require.Equal(t, ProcessResult{Mismatched: 1, ManualReview: 1}, result)
	row = r.f.installments(t, r.contract.ID)[0]
	require.True(t, row.PayoutStatusConflict)
	require.Empty(t, row.PayoutStatusEvidence)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Len(t, r.peer.requests, 1)
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterNullableUnknown(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	original := dispatchForOutcomeCounter(t, r)
	accepted := acceptanceFromInstallment(original)
	before := r.read(t).Payout
	require.Equal(t, original.AmountMinor, before.AllocatedAmountMinor)
	require.Equal(t, original.AmountMinor, before.UnresolvedAmountMinor)
	require.Zero(t, before.AuthoritativelyPaidAmountMinor)

	// UNKNOWN without a provider timestamp is evidence of uncertainty. Repeated
	// reads through the authoritative reconciliation path must not create a
	// second write, release the allocation or manufacture a transition time.
	for i := 0; i < 2; i++ {
		r.f.clock.Set(r.f.clock.Now().Add(time.Minute))
		current := r.f.installments(t, r.contract.ID)[0]
		r.peer.observation = testOutcomeObservation(current, extmerchantsettlement.PayoutUnknown, nil)
		var result ProcessResult
		require.NoError(t, r.uc.reconcileSharedPayout(r.f.ctx, r.worker, current, &result))
		require.Equal(t, ProcessResult{Unresolved: 1}, result)
		current = r.f.installments(t, r.contract.ID)[0]
		require.Equal(t, accepted, acceptanceFromInstallment(current))
		require.Equal(t, model.SentMerchantSettlementInstallmentStatus, current.Status)
		require.Nil(t, current.SucceededAt)
		require.Nil(t, current.FailedAt)
		require.Empty(t, current.PayoutStatusEvidence)
		require.Nil(t, CurrentInstallmentPayout(current).ChangedAt)
		var history []payoutHistoryEntry
		require.NoError(t, json.Unmarshal(current.PayoutStatusHistory, &history))
		require.Len(t, history, 1, "identical timestamp-less observations are deduplicated")
		require.Equal(t, payoutObservationUnordered, history[0].Disposition)
		require.Equal(t, extmerchantsettlement.PayoutUnknown, history[0].Observation.Status)
		require.Nil(t, history[0].Observation.ChangedAt)
		position := r.read(t).Payout
		require.Equal(t, before.AllocatedAmountMinor, position.AllocatedAmountMinor)
		require.Equal(t, before.UnallocatedAmountMinor, position.UnallocatedAmountMinor)
		require.Equal(t, before.UnresolvedAmountMinor, position.UnresolvedAmountMinor)
		require.Zero(t, position.AuthoritativelyPaidAmountMinor)
		require.Len(t, r.peer.requests, 1)
	}

	at := r.f.clock.Now().Add(time.Minute)
	require.Equal(t, ProcessResult{Succeeded: 1}, r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, at))
	require.Equal(t, ProcessResult{}, r.observe(t, 0, extmerchantsettlement.PayoutSucceeded, at))
	current := r.f.installments(t, r.contract.ID)[0]
	require.Equal(t, accepted, acceptanceFromInstallment(current))
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, current.Status)
	require.NotNil(t, current.SucceededAt)
	require.True(t, current.SucceededAt.Equal(at))
	position := r.read(t).Payout
	require.Equal(t, before.AllocatedAmountMinor, position.AllocatedAmountMinor)
	require.Equal(t, before.UnallocatedAmountMinor, position.UnallocatedAmountMinor)
	require.Zero(t, position.UnresolvedAmountMinor)
	require.Equal(t, original.AmountMinor, position.AuthoritativelyPaidAmountMinor)
	require.Len(t, r.peer.requests, 1)
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterCommitFailure(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	row := dispatchForOutcomeCounter(t, r)
	// A deferred constraint trigger deliberately fails at COMMIT, after all
	// updates and accounting have run. It is local to this disposable schema.
	r.f.exec(t, `CREATE FUNCTION reject_counter_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'payout counter test: commit rejected';
END;
$$;
CREATE CONSTRAINT TRIGGER reject_counter_commit
AFTER UPDATE ON merchant_settlement_installments
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW WHEN (NEW.payout_status_evidence IS DISTINCT FROM OLD.payout_status_evidence)
EXECUTE FUNCTION reject_counter_commit();`)
	at := r.f.clock.Now().Add(time.Minute)
	r.f.clock.Set(at)
	observation := testOutcomeObservation(row, extmerchantsettlement.PayoutSucceeded, &at)
	var result ProcessResult
	err := r.uc.applySharedPayoutObservation(
		r.f.ctx,
		r.worker,
		row,
		acceptanceFromInstallment(row),
		observation,
		&result,
	)
	require.ErrorContains(t, err, "payout counter test: commit rejected")
	require.Equal(t, ProcessResult{}, result)
	row = r.f.installments(t, r.contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Empty(t, row.PayoutStatusEvidence)
	require.Nil(t, row.SucceededAt)
	require.Equal(t, model.PendingMerchantSettlementPlanStatus, r.f.plan(t, r.contract.ID).Status)
	r.f.exec(t, `DROP TRIGGER reject_counter_commit ON merchant_settlement_installments; DROP FUNCTION reject_counter_commit();`)
	require.Equal(t, ProcessResult{Succeeded: 1}, observeOutcomeCounter(t, r, extmerchantsettlement.PayoutSucceeded, &at))
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, r.f.installments(t, r.contract.ID)[0].Status)
	require.Len(t, r.peer.requests, 1)
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterConcurrentDuplicates(t *testing.T) {
	r := newReversalFixture(t, commissionZero, settlementAzarFifth)
	dispatchForOutcomeCounter(t, r)
	at := r.f.clock.Now().Add(time.Minute)
	require.Equal(t, ProcessResult{Succeeded: 1}, observeOutcomeCounter(t, r, extmerchantsettlement.PayoutSucceeded, &at))
	row := r.f.installments(t, r.contract.ID)[0]
	reversedAt := at.Add(time.Minute)
	r.f.clock.Set(reversedAt)
	observation := testOutcomeObservation(row, extmerchantsettlement.PayoutReversed, &reversedAt)
	accepted := acceptanceFromInstallment(row)

	// Independent workers and connection pools race the identical FC result.
	otherPool, err := postgres.NewPool(r.f.ctx, r.f.pool.Pool.Config().Copy())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, otherPool.Close()) })
	other := *r.f
	other.pool = otherPool
	otherUC := other.useCase(t, "second-counter-worker", other.client)
	otherWorker, err := NewSettlementLifecycle(
		otherPool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		other.clock,
		r.peer,
		"test-provider",
	)
	require.NoError(t, err)

	type outcome struct {
		result ProcessResult
		err    error
	}

	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	finished := make(chan outcome, 2)
	run := func(uc *UseCase, worker *SettlementLifecycle) {
		ready <- struct{}{}
		<-start
		var result ProcessResult
		err := uc.applySharedPayoutObservation(
			r.f.ctx,
			worker,
			row,
			accepted,
			observation,
			&result,
		)
		finished <- outcome{result, err}
	}
	go run(r.uc, r.worker)
	go run(otherUC, otherWorker)
	<-ready
	<-ready
	close(start)
	first, second := <-finished, <-finished
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.ElementsMatch(t, []ProcessResult{{Reversed: 1}, {}}, []ProcessResult{first.result, second.result})
	persisted := r.f.installments(t, r.contract.ID)[0]
	require.Equal(t, row.SucceededAt, persisted.SucceededAt)
	require.Equal(t, "reversed", CurrentInstallmentPayout(persisted).Status)
	var history []payoutHistoryEntry
	require.NoError(t, json.Unmarshal(persisted.PayoutStatusHistory, &history))
	require.Len(t, history, 3) // success, reversal, and duplicate receipt
	require.Len(t, r.peer.requests, 1)
}

type payoutOutcomeBatchPeer struct {
	pointTestPeer
	clock        *testClock
	outcomes     map[string]extmerchantsettlement.PayoutStatus
	observations map[uuid.UUID]extmerchantsettlement.PayoutStatusObservation
}

func (p *payoutOutcomeBatchPeer) RequestSettlement(ctx context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	accepted, err := p.pointTestPeer.RequestSettlement(ctx, in)
	if err != nil {
		return accepted, err
	}

	at := p.clock.Now()
	id := uuid.MustParse(accepted.PayoutID)
	p.observations[id] = extmerchantsettlement.PayoutStatusObservation{
		PayoutID: id, AllocationID: uuid.MustParse(accepted.AllocationID), Status: p.outcomes[in.SourceID], ChangedAt: &at,
	}
	return accepted, nil
}

func (p *payoutOutcomeBatchPeer) GetSettlementPayoutStatus(_ context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	if observed, ok := p.observations[id]; ok {
		return observed, nil
	}

	return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
}

func TestPostgreSQLSettlement_PayoutOutcomeCounterMixedWorkerBatch(t *testing.T) {
	f := newPGSettlementFixtureWithPolicies(t, commissionZero, settlementAzarFifth)
	uc := f.useCase(t, "mixed-outcomes-worker", f.client)
	peer := &payoutOutcomeBatchPeer{
		pointTestPeer: pointTestPeer{lookupResult: extmerchantsettlement.PositionLookupResult{
			Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
		}},
		clock: f.clock, outcomes: make(map[string]extmerchantsettlement.PayoutStatus), observations: make(map[uuid.UUID]extmerchantsettlement.PayoutStatusObservation),
	}
	statusByContract := make(map[model.ContractID]extmerchantsettlement.PayoutStatus)
	var due time.Time
	for _, status := range []extmerchantsettlement.PayoutStatus{
		extmerchantsettlement.PayoutRequested, extmerchantsettlement.PayoutProcessing, extmerchantsettlement.PayoutUnknown,
		extmerchantsettlement.PayoutSucceeded, extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed,
	} {
		contract := f.contract(t)
		f.activate(t, uc, contract)
		seedRefundWorkerEntitlement(t, f, contract)
		peer.outcomes[contract.ID.String()] = status
		statusByContract[contract.ID] = status
		due = f.installments(t, contract.ID)[0].DueAt
	}
	f.clock.Set(due.Add(time.Hour))
	uc.settings.BatchSize = len(statusByContract)
	worker, err := NewSettlementLifecycle(
		f.pool,
		commandreceiptrp.New(),
		financialcommandexecutionrp.New(),
		f.clock,
		peer,
		"test-provider",
	)
	require.NoError(t, err)
	result, err := uc.ProcessDue(f.ctx, worker)
	require.NoError(t, err)
	require.Equal(t, ProcessResult{
		Claimed: 7, Sent: 7, Reconciled: 7, Requested: 1, Processing: 1, Unknown: 1,
		Succeeded: 1, Failed: 1, Cancelled: 1, Reversed: 1,
	}, result)
	for id, status := range statusByContract {
		row := f.installments(t, id)[0]
		require.Equal(t, string(status), CurrentInstallmentPayout(row).Status)
	}
	require.Len(t, peer.requests, 7)
}
