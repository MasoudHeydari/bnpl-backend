//go:build development && integration

package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/sagarp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/sagaexecutoruc"
)

type cancellationSettlementProvider struct {
	extmerchantsettlement.Client

	submitted  *extmerchantsettlement.ExecuteInput
	settledAt  time.Time
	adjustCall int
}

func (p *cancellationSettlementProvider) Execute(
	_ context.Context,
	input extmerchantsettlement.ExecuteInput,
) (extmerchantsettlement.ExecuteResult, error) {
	if p.submitted != nil {
		if *p.submitted != input {
			return extmerchantsettlement.ExecuteResult{}, extmerchantsettlement.ErrPayloadConflict
		}

		return extmerchantsettlement.ExecuteResult{
			Accepted: true, InstructionID: "settlement-1", ReusedIdempotentResult: true,
		}, nil
	}

	p.submitted = &input

	return extmerchantsettlement.ExecuteResult{Accepted: true, InstructionID: "settlement-1"}, nil
}

func (p *cancellationSettlementProvider) GetStatus(
	_ context.Context,
	input extmerchantsettlement.GetStatusInput,
) (extmerchantsettlement.GetStatusResult, error) {
	payout := p.submitted
	if payout == nil || input.IdempotencyKey != payout.IdempotencyKey ||
		(input.InstructionID != "" && input.InstructionID != "settlement-1") || p.settledAt.IsZero() {
		return extmerchantsettlement.GetStatusResult{Status: extmerchantsettlement.StatusUnknown}, nil
	}

	return extmerchantsettlement.GetStatusResult{
		Status: extmerchantsettlement.StatusSucceeded, IdempotencyKey: payout.IdempotencyKey,
		InstructionID: "settlement-1", SourceType: payout.SourceType, SourceID: payout.SourceID,
		ExternalMerchantID: payout.ExternalMerchantID, MerchantEntitlementID: payout.MerchantEntitlementID,
		Currency: payout.Currency, NetAmountMinor: payout.NetAmountMinor,
		OccurredAt: &p.settledAt, SettledAt: &p.settledAt,
	}, nil
}

func (p *cancellationSettlementProvider) Adjust(
	context.Context,
	extmerchantsettlement.AdjustInput,
) (extmerchantsettlement.AdjustResult, error) {
	p.adjustCall++

	return extmerchantsettlement.AdjustResult{}, extmerchantsettlement.ErrNotSupported
}

// cancellationTimeoutProvider captures a completed command before returning the
// first timeout. Its restarted caller must receive the same authoritative
// result using only the same stored input.
type cancellationTimeoutProvider struct {
	command *extcontractcancellation.RequestCancellationInput
	calls   int
}

func (p *cancellationTimeoutProvider) RequestCancellation(
	_ context.Context,
	input extcontractcancellation.RequestCancellationInput,
) (extcontractcancellation.RequestCancellationResult, error) {
	p.calls++

	if p.command == nil {
		p.command = &input

		return extcontractcancellation.RequestCancellationResult{}, context.DeadlineExceeded
	}

	if *p.command != input {
		const op = "contractuc.cancellationTimeoutProvider.RequestCancellation"
		return extcontractcancellation.RequestCancellationResult{}, extcontractcancellation.Ambiguous(errors.New(op + ": command identity changed"))
	}

	return extcontractcancellation.RequestCancellationResult{Accepted: true, ReusedIdempotentResult: true}, nil
}

func verifyCancellationOfCompletedSettlement(
	t *testing.T,
	f *activationFixture,
	uc *UseCase,
	settlementUC *merchantsettlementuc.UseCase,
	settlementProvider *cancellationSettlementProvider,
	clk *adapterclock.Fixed,
) {
	t.Helper()

	var rowID uuid.UUID
	var due time.Time
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT i.id,i.due_at FROM merchant_settlement_installments i
JOIN merchant_settlement_plans p ON p.id=i.plan_id WHERE p.contract_id=$1`,
		f.contract,
	).Scan(&rowID, &due))
	clk.Time = due.Add(time.Hour)
	dispatched, err := settlementUC.ProcessDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, dispatched.Sent)
	settlementProvider.settledAt = clk.Now()
	clk.Time = clk.Time.Add(10 * time.Minute)
	reconciled, err := settlementUC.ProcessDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, reconciled.Succeeded)

	var subject model.ExternalSubjectID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT external_subject_id FROM customer_profiles WHERE id=$1`,
		f.customer,
	).Scan(&subject))
	input := CancelInput{
		TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		ContractID: model.ContractID(f.contract), ExternalSubjectID: subject,
		IdempotencyKey: "cancel-completed-plan", Reason: model.CustomerRequestedContractCancellationReason,
	}
	cancellationProvider := &cancellationTimeoutProvider{}
	restart := configureRealCancellationSaga(t, uc, cancellationProvider, clk)
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-phase-four-cancel"), "corr-phase-four-cancel")
	_, err = uc.Cancel(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Zero(t, cancellationProvider.calls)
	var status model.ContractStatus
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT status FROM contracts WHERE id=$1`,
		f.contract,
	).Scan(&status))
	require.Equal(t, model.ActiveContractStatus, status)

	uc.CancellationSaga.AllowInitiation = true
	started, err := uc.Cancel(ctx, input)
	require.NoError(t, err)
	require.Equal(t, CancelResultStarted, started.Result)
	require.Equal(t, model.CancelingContractStatus, started.Contract.Status)
	refund := enqueueRefundDuringCancellation(t, f, settlementUC, clk.Now())

	clk.Time = clk.Time.Add(10 * time.Minute)
	require.NoError(t, restart.ProcessDue(ctx))
	require.NoError(t, restart.ProcessDue(ctx))
	uc.CancellationSaga.AllowInitiation = false
	replay, err := uc.Cancel(ctx, input)
	require.NoError(t, err)
	require.Equal(t, CancelResultAlreadyCanceled, replay.Result)
	require.NotNil(t, replay.Contract.CancellationFinancialCoreAcceptedAt)
	require.Equal(t, 2, cancellationProvider.calls)

	assertCanceledSettlementHistory(t, f, settlementProvider, rowID)
	verifyRefundAfterCompletedCancellation(t, f, settlementUC, settlementProvider, refund)
	assertCanceledSettlementHistory(t, f, settlementProvider, rowID)
}

func configureRealCancellationSaga(
	t *testing.T,
	uc *UseCase,
	provider *cancellationTimeoutProvider,
	clk *adapterclock.Fixed,
) *sagaexecutoruc.UseCase {
	t.Helper()

	sagas := sagarp.New()
	definition, err := NewCancellationSagaDefinition(
		uc.pool,
		uc.contract,
		uc.creditAccount,
		provider,
		clk,
		time.Second,
		time.Minute,
		uc.merchantSettlement,
		uc.customerProfile,
	)
	require.NoError(t, err)
	registry, err := saga.NewRegistry(definition)
	require.NoError(t, err)
	makeExecutor := func(worker string) *sagaexecutoruc.UseCase {
		executor := sagaexecutoruc.New(
			uc.pool,
			sagas,
			registry,
			clk,
			worker,
			10,
			time.Minute,
			5*time.Second,
		)
		require.NoError(t, executor.Validate())

		return executor
	}
	uc.cancellationSagaDefinition = definition
	uc.cancellationSagaRepo = sagas
	uc.cancellationSagaExecutor = makeExecutor("cancellation-before-restart")
	uc.outbox = outboxrp.New()
	uc.auditDestination = "audit-events"
	uc.observer = newTestObserver(t)
	generator := mock.NewIdentifierGenerator(t)
	generator.EXPECT().Generate().Return(uuid.NewString()).Once()
	uc.idGenerator = generator

	return makeExecutor("cancellation-after-restart")
}

func assertCanceledSettlementHistory(
	t *testing.T,
	f *activationFixture,
	provider *cancellationSettlementProvider,
	rowID uuid.UUID,
) {
	t.Helper()

	var planStatus, commissionStatus, installmentStatus, instructionID string
	var recoverable, amount uint64
	var succeededAt time.Time
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT p.status,p.recoverable_amount_minor,m.status,i.status,i.amount_minor,
i.financial_settlement_instruction_id,i.succeeded_at
FROM merchant_settlement_plans p JOIN merchant_commissions m ON m.contract_id=p.contract_id
JOIN merchant_settlement_installments i ON i.plan_id=p.id WHERE i.id=$1`,
		rowID,
	).Scan(
		&planStatus,
		&recoverable,
		&commissionStatus,
		&installmentStatus,
		&amount,
		&instructionID,
		&succeededAt,
	))
	require.Equal(t, string(model.CompletedMerchantSettlementPlanStatus), planStatus)
	require.Equal(t, string(model.CanceledMerchantCommissionStatus), commissionStatus)
	require.Equal(t, string(model.SucceededMerchantSettlementInstallmentStatus), installmentStatus)
	require.Equal(t, uint64(189), amount)
	require.Equal(t, amount, recoverable)
	require.Equal(t, "settlement-1", instructionID)
	require.True(t, provider.settledAt.Equal(succeededAt))
}

func enqueueRefundDuringCancellation(
	t *testing.T,
	f *activationFixture,
	settlementUC *merchantsettlementuc.UseCase,
	occurredAt time.Time,
) model.AuthoritativeMerchantRefund {
	t.Helper()

	var merchantID model.ExternalMerchantID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT m.external_merchant_id FROM merchant_profiles m JOIN contracts c ON c.merchant_profile_id=m.id
WHERE c.id=$1`,
		f.contract,
	).Scan(&merchantID))

	refund := model.AuthoritativeMerchantRefund{
		EventID: "late-refund-event", RefundID: "late-refund", ContractID: model.ContractID(f.contract), Revision: 1,
		FinancialRefundRef: "financial-late-refund", ExternalMerchantID: merchantID, Currency: model.IRRCurrency,
		RemainingGrossAmountMinor: 100, ReasonCode: "merchant_return", OccurredAt: occurredAt, CorrelationID: "phase-four",
	}
	require.NoError(t, settlementUC.AcceptAuthoritativeRefund(f.ctx, refund))
	require.NoError(t, settlementUC.ProcessAuthoritativeRefunds(f.ctx))

	var applied bool
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT applied_at IS NOT NULL FROM merchant_settlement_refund_inbox WHERE event_id=$1`,
		refund.EventID,
	).Scan(&applied))
	require.False(t, applied, "refund stays durable while cancellation has no final result")

	return refund
}

func verifyRefundAfterCompletedCancellation(
	t *testing.T,
	f *activationFixture,
	settlementUC *merchantsettlementuc.UseCase,
	provider *cancellationSettlementProvider,
	refund model.AuthoritativeMerchantRefund,
) {
	t.Helper()

	require.NoError(t, settlementUC.AcceptAuthoritativeRefund(f.ctx, refund))
	require.NoError(t, settlementUC.ProcessAuthoritativeRefunds(f.ctx))
	require.NoError(t, settlementUC.ProcessRecoveries(f.ctx))
	require.Zero(t, provider.adjustCall)

	var result string
	var delta uint64
	var applied time.Time
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT a.state,a.recovery_delta_amount_minor,i.applied_at
FROM merchant_settlement_adjustments a JOIN merchant_settlement_refund_inbox i ON i.contract_id=a.contract_id
WHERE a.contract_id=$1 AND i.event_id=$2`,
		f.contract,
		refund.EventID,
	).Scan(&result, &delta, &applied))
	require.Equal(t, string(model.MerchantRecoveryNotRequired), result)
	require.Zero(t, delta)
	require.False(t, applied.IsZero())
}
