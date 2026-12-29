//go:build development && integration

package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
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

	submitted  *extmerchantsettlement.SettlementCommand
	acceptance extmerchantsettlement.SettlementAcceptance
	settledAt  time.Time
	adjustCall int
}

func (p *cancellationSettlementProvider) LookupSettlementPosition(
	_ context.Context, entitlement model.ExternalMerchantEntitlementID,
) (extmerchantsettlement.PositionLookupResult, error) {
	if entitlement.IsZero() {
		return extmerchantsettlement.PositionLookupResult{}, extmerchantsettlement.ErrPayloadConflict
	}
	return extmerchantsettlement.PositionLookupResult{
		Outcome:  extmerchantsettlement.PositionLookupActive,
		Position: extmerchantsettlement.SettlementPosition{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("cancellation-settlement-position:"+entitlement.String())), Version: 2},
	}, nil
}

func (p *cancellationSettlementProvider) ActivateNewPosition(context.Context, extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	return extmerchantsettlement.SettlementPosition{}, extmerchantsettlement.ErrNotSupported
}

func (p *cancellationSettlementProvider) RequestSettlement(_ context.Context, input extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	if p.submitted != nil {
		if *p.submitted != input {
			return extmerchantsettlement.SettlementAcceptance{}, extmerchantsettlement.ErrPayloadConflict
		}
		return p.acceptance, nil
	}
	p.submitted = &input
	p.acceptance = extmerchantsettlement.SettlementAcceptance{AllocationID: uuid.NewString(), PayoutID: uuid.NewString(), PayoutAttemptID: uuid.NewString()}
	return p.acceptance, nil
}

func (p *cancellationSettlementProvider) GetSettlementPayoutStatus(_ context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	if p.submitted == nil || id.String() != p.acceptance.PayoutID {
		return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
	}
	result := extmerchantsettlement.PayoutStatusObservation{PayoutID: id, AllocationID: uuid.MustParse(p.acceptance.AllocationID), Status: extmerchantsettlement.PayoutUnknown}
	if !p.settledAt.IsZero() {
		result.Status = extmerchantsettlement.PayoutSucceeded
		result.ChangedAt = &p.settledAt
	}
	return result, nil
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
	command *extcontractcancellation.FinancingCancellationCommand
	receipt extcontractcancellation.FinancingCancellationReceipt
	calls   int
}

func (p *cancellationTimeoutProvider) ApplyFinancingCancellation(_ context.Context, input extcontractcancellation.FinancingCancellationCommand) (extcontractcancellation.FinancingCancellationReceipt, error) {
	p.calls++
	if p.command == nil {
		p.command = &input
		p.receipt = extcontractcancellation.FinancingCancellationReceipt{
			CancellationID: uuid.NewString(), MerchantEntitlementID: input.MerchantEntitlementID, CommittedAt: time.Now().UTC(),
			DebtAdjustment: extcontractcancellation.CancellationDebtAdjustment{AdjustmentID: uuid.NewString(), Currency: input.Expected.Currency, PrincipalMinor: input.Expected.PrincipalMinor},
		}
		if input.Expected.UpfrontRefundMinor > 0 {
			p.receipt.WalletRefund = &extcontractcancellation.CancellationWalletRefund{WalletPostingID: uuid.NewString(), Currency: input.Expected.Currency, RefundedMinor: input.Expected.UpfrontRefundMinor, WalletBalanceAfterMinor: input.Expected.UpfrontRefundMinor}
		}
		return extcontractcancellation.FinancingCancellationReceipt{}, context.DeadlineExceeded
	}
	return p.GetFinancingCancellationStatus(context.Background(), input)
}
func (p *cancellationTimeoutProvider) GetFinancingCancellationStatus(_ context.Context, input extcontractcancellation.FinancingCancellationCommand) (extcontractcancellation.FinancingCancellationReceipt, error) {
	if p.command == nil {
		return extcontractcancellation.FinancingCancellationReceipt{}, extcontractcancellation.ErrReceiptNotFound
	}
	if *p.command != input {
		return extcontractcancellation.FinancingCancellationReceipt{}, extcontractcancellation.Ambiguous(errors.New("command identity changed"))
	}
	return p.receipt, nil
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

	terminal := uuid.New()
	f.exec(t, `INSERT INTO merchant_terminals(id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status)
SELECT $1,o.id,o.external_merchant_id,1,'pos','active' FROM merchant_outlets o JOIN contracts c ON c.merchant_outlet_id=o.id WHERE c.id=$2`, terminal, f.contract)
	f.exec(t, `INSERT INTO checkout_sessions(merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,merchant_terminal_id,idempotency_key,merchant_order_id,public_token,origin,return_destination,return_url,requested_amount_minor,currency,status,expires_at,decision_id,contract_id,verification_pending_at,verification_deadline_at,verification_policy_version,completion_method,merchant_verified_at,merchant_verified_terminal_id,completed_at)
SELECT merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,$1,$2,$3,'cs_'||md5(random()::text)||md5(random()::text),'external_partner','default','https://merchant.example/return',requested_amount_minor,currency,'completed',$4::timestamptz+interval '1 day',decision_id,id,$4,$4::timestamptz+interval '30 minutes','fixture-policy','merchant_verified',$4::timestamptz+interval '1 minute',$1,$4::timestamptz+interval '1 minute'
FROM contracts WHERE id=$5`, terminal, uuid.NewString(), uuid.NewString(), clk.Now(), f.contract)

	var rowID uuid.UUID
	var due time.Time
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT i.id,i.due_at FROM merchant_settlement_installments i
JOIN merchant_settlement_plans p ON p.id=i.plan_id WHERE p.contract_id=$1`,
		f.contract,
	).Scan(&rowID, &due))
	clk.Time = due.Add(time.Hour)
	lifecycle, err := merchantsettlementuc.NewSettlementLifecycle(f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New(), clk, settlementProvider, "cancellation-fixture")
	require.NoError(t, err)
	dispatched, err := settlementUC.ProcessDue(f.ctx, lifecycle)
	require.NoError(t, err)
	require.Equal(t, 1, dispatched.Sent)
	settlementProvider.settledAt = clk.Now()
	clk.Time = clk.Time.Add(10 * time.Minute)
	reconciled, err := settlementUC.ProcessDue(f.ctx, lifecycle)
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
	var sagaError string
	_ = f.pool.Pool.QueryRow(f.ctx, "SELECT coalesce(last_error,'') FROM saga_instances WHERE subject_id=$1 ORDER BY created_at DESC LIMIT 1", f.contract.String()).Scan(&sagaError)
	require.Equal(t, CancelResultAlreadyCanceled, replay.Result, "saga error: %s", sagaError)
	require.NotNil(t, replay.Contract.CancellationFinancialCoreAcceptedAt)
	require.Equal(t, 1, cancellationProvider.calls)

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
		financialcommandexecutionrp.New(), uc.installment, uc.installmentCharge,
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
	require.Equal(t, provider.acceptance.PayoutID, instructionID)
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
