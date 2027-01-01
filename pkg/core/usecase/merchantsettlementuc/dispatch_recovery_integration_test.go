//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

// durableDispatchPeer stores a provider-side command across BNPL worker restarts.
type durableDispatchPeer struct {
	*fakeClient
	clock          *testClock
	accepted       *extmerchantsettlement.ExecuteInput
	calls          []extmerchantsettlement.ExecuteInput
	lookup         extmerchantsettlement.Status
	authority      extmerchantsettlement.DispatchRetryAuthority
	loseACK        bool
	wrongKey       bool
	reportConflict bool
}

func (p *durableDispatchPeer) Execute(
	_ context.Context,
	input extmerchantsettlement.ExecuteInput,
) (extmerchantsettlement.ExecuteResult, error) {
	p.calls = append(p.calls, input)
	if p.reportConflict || (p.accepted != nil && !reflect.DeepEqual(*p.accepted, input)) {
		return extmerchantsettlement.ExecuteResult{}, extmerchantsettlement.ErrPayloadConflict
	}

	if p.accepted == nil {
		p.accepted = &input
	}

	if p.loseACK {
		p.loseACK = false

		return extmerchantsettlement.ExecuteResult{}, context.DeadlineExceeded
	}

	return extmerchantsettlement.ExecuteResult{
		InstructionID:          "fc-durable-instruction",
		AttemptID:              "fc-durable-attempt",
		Accepted:               true,
		ReusedIdempotentResult: len(p.calls) > 1,
	}, nil
}

func (p *durableDispatchPeer) GetStatus(
	_ context.Context,
	input extmerchantsettlement.GetStatusInput,
) (extmerchantsettlement.GetStatusResult, error) {
	key := input.IdempotencyKey
	if p.wrongKey {
		key += "-not-the-same-key"
	}

	result := extmerchantsettlement.GetStatusResult{
		Status:                 p.lookup,
		IdempotencyKey:         key,
		DispatchRetryAuthority: p.authority,
	}
	if p.accepted != nil &&
		(p.lookup == extmerchantsettlement.StatusAccepted || p.lookup == extmerchantsettlement.StatusSucceeded) {
		occurredAt := p.clock.Now().UTC()
		result.InstructionID = "fc-durable-instruction"
		result.AttemptID = "fc-durable-attempt"
		result.SourceType = p.accepted.SourceType
		result.SourceID = p.accepted.SourceID
		result.ExternalMerchantID = p.accepted.ExternalMerchantID
		result.MerchantEntitlementID = p.accepted.MerchantEntitlementID
		result.Currency = p.accepted.Currency
		result.NetAmountMinor = p.accepted.NetAmountMinor
		result.OccurredAt = &occurredAt
	}

	return result, nil
}

func persistDispatchBeforeRPC(
	t *testing.T,
	f *pgSettlementFixture,
	uc *UseCase,
) (model.Contract, executionTarget) {
	t.Helper()

	contract := f.contract(t)
	f.activate(t, uc, contract)
	row := f.installments(t, contract.ID)[0]
	f.clock.Set(row.DueAt.Add(time.Hour))

	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	target, persisted, err := uc.prepareExecution(f.ctx, claimed[0])
	require.NoError(t, err)
	require.True(t, persisted)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, target.installment.Status)
	require.Equal(t, row.IdempotencyKey, target.installment.IdempotencyKey)

	return contract, target
}

func runNextDispatchReconciliation(
	t *testing.T,
	f *pgSettlementFixture,
	uc *UseCase,
	contract model.Contract,
) ProcessResult {
	t.Helper()

	row := f.installments(t, contract.ID)[0]
	require.NotNil(t, row.NextReconcileAt)
	f.clock.Set(row.NextReconcileAt.Add(time.Second))

	out, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)

	return out
}

func TestPostgreSQLDispatchRecovery_CrashBeforeRPCRequiresCertifiedFencedAbsence(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	peer := &durableDispatchPeer{
		fakeClient: f.client,
		clock:      f.clock,
		lookup:     extmerchantsettlement.StatusUnknown,
	}
	contract, target := persistDispatchBeforeRPC(t, f, f.useCase(t, "old-replica", peer))
	require.Empty(t, peer.calls)
	require.Nil(t, peer.accepted)

	restart := f.useCase(t, "new-replica", peer)
	var result ProcessResult
	for range repo.MerchantSettlementManualReviewAttempts {
		result = runNextDispatchReconciliation(t, f, restart, contract)
		require.Equal(t, 1, result.Unresolved)
		require.Zero(t, result.Failed)
	}

	require.Equal(t, 1, result.ManualReview)
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, ptrDispatchTest("manual_review_unresolved_dispatch"), row.LastErrorCode)
	require.Empty(t, peer.calls)

	peer.lookup = extmerchantsettlement.StatusNotFound
	result = runNextDispatchReconciliation(t, f, restart, contract)
	require.Zero(t, result.Sent)
	require.Empty(t, peer.calls, "ordinary NotFound is not proof of absence")

	peer.authority = extmerchantsettlement.DispatchRetryFencedAbsence
	peer.wrongKey = true
	result = runNextDispatchReconciliation(t, f, restart, contract)
	require.Zero(t, result.Sent)
	require.Empty(t, peer.calls, "authority for another key cannot authorize anything")

	peer.wrongKey = false
	result = runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, result.Sent)
	require.Len(t, peer.calls, 1)

	input := peer.calls[0]
	require.Equal(t, target.installment.IdempotencyKey, input.IdempotencyKey)
	require.Equal(t, target.installment.ID.String(), input.SourceID)
	require.Equal(t, InstallmentSourceType, input.SourceType)
	require.Equal(t, target.externalMerchantID, input.ExternalMerchantID)
	require.Equal(t, target.entitlementID, input.MerchantEntitlementID)
	require.Equal(t, string(target.plan.Currency), input.Currency)
	require.Equal(t, target.installment.AmountMinor, uint64(input.NetAmountMinor))
	require.True(t, target.installment.DueAt.Equal(input.DueAt))

	var stale ProcessResult
	require.NoError(t, restart.markSent(f.ctx, target.installment, "stale-ack", "", &stale))
	require.Zero(t, stale.Sent)
	require.Equal(t, 1, stale.Unresolved)

	peer.lookup = extmerchantsettlement.StatusSucceeded
	result = runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, result.Succeeded)
	row = f.installments(t, contract.ID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, row.Status)
	require.Nil(t, row.LastErrorCode)
	require.Equal(t, ptrDispatchTest("fc-durable-instruction"), row.FinancialSettlementInstructionID)
	require.Len(t, peer.calls, 1)
}

func TestPostgreSQLDispatchRecovery_LostACKReplayReusesTheFinancialCommand(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	peer := &durableDispatchPeer{
		fakeClient: f.client,
		clock:      f.clock,
		lookup:     extmerchantsettlement.StatusUnknown,
		loseACK:    true,
	}
	worker := f.useCase(t, "worker", peer)
	contract, target := persistDispatchBeforeRPC(t, f, worker)

	var first ProcessResult
	_, err := worker.executeTarget(f.ctx, target, &first)
	require.NoError(t, err)
	require.Equal(t, 1, first.Unresolved)
	require.Len(t, peer.calls, 1)
	require.NotNil(t, peer.accepted)

	conflict := *peer.accepted
	conflict.NetAmountMinor++
	_, err = peer.Execute(f.ctx, conflict)
	require.ErrorIs(t, err, extmerchantsettlement.ErrPayloadConflict)
	require.Equal(t, peer.calls[0], *peer.accepted)

	peer.authority = extmerchantsettlement.DispatchRetryExactReplay
	restart := f.useCase(t, "restart", peer)
	out := runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, out.Sent)
	require.Len(t, peer.calls, 3)
	require.Equal(t, peer.calls[0], peer.calls[2], "replay submits exactly the original command")
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, ptrDispatchTest("fc-durable-instruction"), row.FinancialSettlementInstructionID)

	out = runNextDispatchReconciliation(t, f, restart, contract)
	require.Zero(t, out.Sent, "known ACK needs no new Execute")
	require.Len(t, peer.calls, 3)

	peer.lookup = extmerchantsettlement.StatusSucceeded
	out = runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, out.Succeeded)
	require.Len(t, peer.calls, 3)
}

func TestPostgreSQLDispatchRecovery_StatusFindsAcceptedInstructionWithoutExecute(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	peer := &durableDispatchPeer{
		fakeClient: f.client,
		clock:      f.clock,
		lookup:     extmerchantsettlement.StatusAccepted,
		loseACK:    true,
	}
	worker := f.useCase(t, "old", peer)
	contract, target := persistDispatchBeforeRPC(t, f, worker)

	var first ProcessResult
	_, err := worker.executeTarget(f.ctx, target, &first)
	require.NoError(t, err)
	require.Len(t, peer.calls, 1)

	restart := f.useCase(t, "new", peer)
	out := runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, out.Sent)
	require.Zero(t, out.Succeeded)
	require.Len(t, peer.calls, 1, "lookup already supplied an ACK")

	row := f.installments(t, contract.ID)[0]
	require.Equal(t, ptrDispatchTest("fc-durable-instruction"), row.FinancialSettlementInstructionID)
}

func TestPostgreSQLDispatchRecovery_RecordErrorDoesNotStopIndependentClaims(t *testing.T) {
	// Seed the missing external identity before constructing its exact outlet.
	// Mutating the parent identity afterwards would violate the composite FK.
	f := newPGSettlementFixtureWithMerchantExternal(t, commissionThreePercent, settlementAzarFifth, uuid.Nil)
	worker := f.useCase(t, "worker", f.client)
	invalid := f.contract(t)
	f.activate(t, worker, invalid)
	f.merchant, f.agreementID = uuid.New(), uuid.New()
	f.exec(
		t,
		`INSERT INTO merchant_profiles(
			id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction
		) VALUES($1,$2,'settlement-batch-healthy','active','low',12,'IR')`,
		f.merchant,
		uuid.New(),
	)
	f.exec(
		t,
		agreementfixture.InsertTypedMerchantAgreementSQL,
		f.merchant,
		f.agreementID,
		string(fixtureSignedTerms(t, f.policies, f.activatedAt)),
	)
	f.outlet, f.terminal = f.seedMerchantPOS(t, f.merchant)
	healthy := f.contract(t)
	f.activate(t, worker, healthy)
	f.clock.Set(f.installments(t, invalid.ID)[0].DueAt.Add(time.Hour))

	result, err := worker.processLegacyFixtureDue(f.ctx)
	require.ErrorContains(t, err, "settlement merchant identity is unavailable")
	require.Equal(t, 2, result.Claimed)
	require.Positive(t, result.Unresolved, "includes the record error and may include reconciliation")
	require.Equal(t, 1, result.Sent)

	failedRow := f.installments(t, invalid.ID)[0]
	require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, failedRow.Status)
	require.Nil(t, failedRow.DispatchMerchantID)
	healthyRow := f.installments(t, healthy.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, healthyRow.Status)
	require.Equal(t, []string{healthyRow.IdempotencyKey}, f.client.executeKeys())
}

func TestPostgreSQLDispatchRecovery_ExplicitConflictRequiresManualReviewWithoutAnotherReplay(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	peer := &durableDispatchPeer{
		fakeClient: f.client,
		clock:      f.clock,
		lookup:     extmerchantsettlement.StatusUnknown,
		loseACK:    true,
	}
	worker := f.useCase(t, "old", peer)
	contract, target := persistDispatchBeforeRPC(t, f, worker)

	var first ProcessResult
	_, err := worker.executeTarget(f.ctx, target, &first)
	require.NoError(t, err)
	require.Len(t, peer.calls, 1)

	peer.authority = extmerchantsettlement.DispatchRetryExactReplay
	peer.reportConflict = true
	restart := f.useCase(t, "new", peer)
	out := runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, out.ManualReview)
	require.Equal(t, 1, out.Mismatched)
	require.Equal(t, 1, out.Unresolved)
	require.Zero(t, out.Failed)
	require.Len(t, peer.calls, 2)

	row := f.installments(t, contract.ID)[0]
	require.Equal(t, ptrDispatchTest(repo.MerchantSettlementResultMismatch), row.LastErrorCode)

	peer.reportConflict = false
	out = runNextDispatchReconciliation(t, f, restart, contract)
	require.Zero(t, out.Sent)
	require.Len(t, peer.calls, 2, "contradictory provider responses do not authorize another replay")

	peer.lookup = extmerchantsettlement.StatusSucceeded
	out = runNextDispatchReconciliation(t, f, restart, contract)
	require.Equal(t, 1, out.Succeeded)
	require.Len(t, peer.calls, 2)
}

func ptrDispatchTest(value string) *string {
	return &value
}
