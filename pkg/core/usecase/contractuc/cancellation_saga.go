package contractuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcontractcancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

const (
	contractCancellationSagaType    model.SagaType              = "contract_cancellation_request"
	contractCancellationSagaVersion model.SagaDefinitionVersion = 1

	contractCancellationLocalStartedStep     model.SagaStep = "contract_cancellation_local_started"
	contractCancellationExternalStep         model.SagaStep = "contract_cancellation_external_request"
	contractCancellationExternalAcceptedStep model.SagaStep = "contract_cancellation_external_accepted"

	contractCancellationSagaSubjectType = "contract"
	maxFinancingCancellationDispatches  = 3
)

// CancellationSagaDefinition describes the durable contract-cancellation
// process executed by the generic Saga executor.
//
// The local cancellation start is committed before the external request. If the
// external request is definitively rejected, the local start is compensated by
// returning the contract from canceling to active. Retryable failures keep the
// external step runnable with a delayed NextAttemptAt.
type CancellationSagaDefinition struct {
	localStep    *cancellationLocalStartedStep
	externalStep *cancellationExternalRequestStep
	acceptedStep *cancellationExternalAcceptedStep
}

var _ saga.Definition = (*CancellationSagaDefinition)(nil)

// NewCancellationSagaDefinition constructs the contract-cancellation Saga
// definition and its business steps.
func NewCancellationSagaDefinition(
	pool repo.Pool,
	contractRepo repo.Contract,
	creditAccount repo.CreditAccount,
	client extcontractcancellation.Client,
	clk clock.Clock,
	retryBaseDelay time.Duration,
	retryMaxDelay time.Duration,
	merchantSettlement MerchantSettlementPlanner,
	profiles repo.CustomerProfile,
	financialExecutions repo.FinancialCommandExecutions,
	installments repo.Installment,
	charges repo.InstallmentCharge,
) (*CancellationSagaDefinition, error) {
	const op = "contractuc.NewCancellationSagaDefinition"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if contractRepo == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if creditAccount == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if client == nil {
		return nil, fmt.Errorf("%s: contract cancellation client is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if retryBaseDelay <= 0 {
		return nil, fmt.Errorf("%s: contract cancellation saga retry base delay must be positive", op)
	}

	if retryMaxDelay < retryBaseDelay {
		return nil, fmt.Errorf("%s: contract cancellation saga retry max delay must be greater than or equal to retry base delay", op)
	}

	if missingDependency(merchantSettlement) {
		return nil, fmt.Errorf("%s: merchant settlement planner is required", op)
	}

	if missingDependency(profiles) {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if missingDependency(financialExecutions) || missingDependency(installments) || missingDependency(charges) {
		return nil, fmt.Errorf("%s: cancellation financial journal and obligation repositories are required", op)
	}

	local := &cancellationLocalStartedStep{
		contract: contractRepo,
		clock:    clk,
		profiles: profiles,
	}
	external := &cancellationExternalRequestStep{
		pool:                pool,
		contract:            contractRepo,
		client:              client,
		installments:        installments,
		financialExecutions: financialExecutions,
		clock:               clk,
		retryBaseDelay:      retryBaseDelay,
		retryMaxDelay:       retryMaxDelay,
	}
	accepted := &cancellationExternalAcceptedStep{
		financialExecutions: financialExecutions,
		installments:        installments,
		charges:             charges,
		contract:            contractRepo,
		creditAccount:       creditAccount,
		clock:               clk,
		retryBaseDelay:      retryBaseDelay,
		retryMaxDelay:       retryMaxDelay,
		merchantSettlement:  merchantSettlement,
		profiles:            profiles,
	}

	return &CancellationSagaDefinition{
		localStep:    local,
		externalStep: external,
		acceptedStep: accepted,
	}, nil
}

// Type returns the stable Saga type.
func (d *CancellationSagaDefinition) Type() model.SagaType {
	return contractCancellationSagaType
}

// Version returns the immutable definition version.
func (d *CancellationSagaDefinition) Version() model.SagaDefinitionVersion {
	return contractCancellationSagaVersion
}

// InitialStep returns the durable local-start milestone.
func (d *CancellationSagaDefinition) InitialStep() model.SagaStep {
	return contractCancellationLocalStartedStep
}

// IsForwardTerminalStep reports that the authoritative synchronous Financial Core
// result has been durably applied to the local contract.
func (d *CancellationSagaDefinition) IsForwardTerminalStep(step model.SagaStep) bool {
	return step == contractCancellationExternalAcceptedStep
}

// Step resolves a stable step identifier to its implementation.
func (d *CancellationSagaDefinition) Step(name model.SagaStep) (saga.Step, bool) {
	switch name {
	case contractCancellationLocalStartedStep:
		return d.localStep, true

	case contractCancellationExternalStep:
		return d.externalStep, true

	case contractCancellationExternalAcceptedStep:
		return d.acceptedStep, true

	default:
		return nil, false
	}
}

// CompensationFor declares how completed forward work is compensated.
func (d *CancellationSagaDefinition) CompensationFor(
	completedStep model.SagaStep,
) (saga.Compensation, bool) {
	switch completedStep {
	case contractCancellationLocalStartedStep:
		return saga.Compensation{Mode: saga.CompensationModeDirect}, true

	case contractCancellationExternalStep, contractCancellationExternalAcceptedStep:
		return saga.Compensation{Mode: saga.CompensationModeNone}, true

	default:
		return saga.Compensation{}, false
	}
}

// CanTransition defines the forward graph. Direct compensation reuses the
// completed local step and therefore does not require a compensating-step edge.
func (d *CancellationSagaDefinition) CanTransition(
	phase model.SagaPhase,
	from model.SagaStep,
	to model.SagaStep,
) bool {
	if phase != model.ForwardSagaPhase {
		return false
	}

	switch from {
	case contractCancellationLocalStartedStep:
		return to == contractCancellationExternalStep

	case contractCancellationExternalStep:
		return to == contractCancellationExternalAcceptedStep

	default:
		return false
	}
}

type cancellationLocalStartedStep struct {
	profiles repo.CustomerProfile
	contract repo.Contract
	clock    clock.Clock
}

var (
	_ saga.TransactionalStep              = (*cancellationLocalStartedStep)(nil)
	_ saga.TransactionalCompensatableStep = (*cancellationLocalStartedStep)(nil)
)

// Name returns the saga step name.
func (s *cancellationLocalStartedStep) Name() model.SagaStep {
	return contractCancellationLocalStartedStep
}

// ExecuteTx validates the local cancellation milestone. The command that starts
// the Saga performs active -> canceling and Saga creation in the same local
// transaction, then records this step as completed before the transaction
// commits. ExecuteTx remains available so the definition is self-contained and
// the step can be validated consistently by the generic executor.
func (s *cancellationLocalStartedStep) ExecuteTx(
	ctx context.Context,
	tx repo.Tx,
	instance model.SagaInstance,
) (saga.StepResult, error) {
	const op = "contractuc.cancellationLocalStartedStep.ExecuteTx"

	contractID, err := cancellationSagaContractID(instance)
	if err != nil {
		return saga.StepResult{}, err
	}

	contractQ := s.contract.Tx(tx)
	if err := lockCancellationCustomer(ctx, tx, s.profiles, contractQ, contractID); err != nil {
		return saga.StepResult{}, err
	}
	contractRow, err := contractQ.LockByID(ctx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}

	if contractRow.Status != model.CancelingContractStatus {
		return saga.StepResult{}, fmt.Errorf(
			"%s: contract cancellation saga expected canceling contract %s, got %s", op, contractID,
			contractRow.Status,
		)
	}

	next := contractCancellationExternalStep
	return saga.StepResult{
		Outcome:  saga.StepOutcomeCompleted,
		NextStep: &next,
	}, nil
}

// CompensateTx reverses only the local cancellation-start state after the
// external request has been definitively rejected. It must never be selected
// for timeout or ambiguous outcomes.
func (s *cancellationLocalStartedStep) CompensateTx(
	ctx context.Context,
	tx repo.Tx,
	instance model.SagaInstance,
) (saga.StepResult, error) {
	contractID, err := cancellationSagaContractID(instance)
	if err != nil {
		return saga.StepResult{}, err
	}

	contractQ := s.contract.Tx(tx)
	if err := lockCancellationCustomer(ctx, tx, s.profiles, contractQ, contractID); err != nil {
		return saga.StepResult{}, err
	}
	contractRow, err := contractQ.LockByID(ctx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}

	switch contractRow.Status {
	case model.ActiveContractStatus:
		// Defensive idempotency: if a previous attempt already restored the local
		// state in the same logical compensation path, no further write is needed.
		return saga.StepResult{Outcome: saga.StepOutcomeCompleted}, nil

	case model.CancelingContractStatus:
		if contractRow.CancellationFinancialCoreAcceptedAt != nil {
			reason := fmt.Sprintf(
				"contract %s external cancellation was already accepted before compensation",
				contractID,
			)
			return saga.StepResult{
				Outcome: saga.StepOutcomeReconcile,
				Reason:  &reason,
			}, nil
		}

		if err := contractRow.Status.ValidateTransitionTo(model.ActiveContractStatus); err != nil {
			return saga.StepResult{}, err
		}

		if _, err := contractQ.RestoreActiveAfterCancellationRejected(
			ctx,
			contractID,
			s.clock.Now().UTC(),
		); err != nil {
			return saga.StepResult{}, err
		}

		return saga.StepResult{Outcome: saga.StepOutcomeCompleted}, nil

	default:
		reason := fmt.Sprintf("contract %s moved to %s while cancellation compensation was pending", contractID, contractRow.Status)
		return saga.StepResult{
			Outcome: saga.StepOutcomeReconcile,
			Reason:  &reason,
		}, nil
	}
}

type cancellationExternalRequestStep struct {
	installments        repo.Installment
	pool                repo.Pool
	contract            repo.Contract
	client              extcontractcancellation.Client
	financialExecutions repo.FinancialCommandExecutions
	clock               clock.Clock
	retryBaseDelay      time.Duration
	retryMaxDelay       time.Duration
}

var _ saga.ExternalStep = (*cancellationExternalRequestStep)(nil)

// Name returns the saga step name.
func (s *cancellationExternalRequestStep) Name() model.SagaStep {
	return contractCancellationExternalStep
}

// Execute performs the authoritative synchronous cancellation request. The call
// intentionally runs outside a local database transaction. A successful result
// means Financial Core has completed the requested cancellation operation.
func (s *cancellationExternalRequestStep) Execute(
	ctx context.Context,
	instance model.SagaInstance,
) (saga.StepResult, error) {
	const op = "contractuc.cancellationExternalRequestStep.Execute"

	contractRow, err := s.loadContract(ctx, instance)
	if err != nil {
		return saga.StepResult{}, err
	}

	if contractRow.Status != model.CancelingContractStatus {
		reason := fmt.Sprintf("contract %s is %s while external cancellation step is runnable", contractRow.ID, contractRow.Status)
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}

	if contractRow.CancellationFinancialCoreIdempotencyKey == nil ||
		contractRow.CancellationReason == nil ||
		(*contractRow.CancellationReason == model.CustomerRequestedContractCancellationReason && (contractRow.CancellationTenantID == nil || contractRow.CancellationContextID == nil)) {
		return saga.StepResult{}, fmt.Errorf("%s: canceling contract %s has incomplete cancellation metadata", op, contractRow.ID)
	}

	var command extcontractcancellation.FinancingCancellationCommand
	err = s.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var readErr error
			installmentQ := s.installments.Tx(tx)
			activeClaims, claimErr := installmentQ.HasUnreleasedRepaymentClaims(ctx, contractRow.ID)
			if claimErr != nil {
				return claimErr
			}
			if activeClaims {
				return fmt.Errorf("unreleased repayment batch claims require financial reconciliation")
			}
			command, readErr = cancellationCommandTx(ctx, tx, s.financialExecutions, contractRow)
			return readErr
		})
	})
	if err != nil {
		reason := boundedCancellationSagaReason(err.Error())
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}
	ctx = cancellationCorrelationContext(ctx, instance.CorrelationID, financingCancellationCommandID(contractRow).String())
	// Persist immutable operation before external dispatch, and always probe
	// the exact receipt first. A missing receipt permits exact replay only.
	_, err = commandreceipt.RunExclusive(ctx, s.pool, s.financialExecutions, commandreceipt.ExecutionRequest{
		CommandID: financingCancellationCommandID(contractRow), Operation: financingCancellationOperation,
		Intent: command, Policy: commandreceipt.ReplayExactIdempotent, Clock: s.clock,
		MaxDispatches: maxFinancingCancellationDispatches, Lease: 2 * time.Minute,
	}, func(ctx context.Context) (extcontractcancellation.FinancingCancellationReceipt, error) {
		receipt, lookupErr := s.client.GetFinancingCancellationStatus(ctx, command)
		if errors.Is(lookupErr, extcontractcancellation.ErrReceiptNotFound) {
			receipt, lookupErr = s.client.ApplyFinancingCancellation(ctx, command)
		}
		if lookupErr != nil {
			return receipt, lookupErr
		}
		return receipt, receipt.Validate(command)
	})
	if err == nil {
		next := contractCancellationExternalAcceptedStep
		return saga.StepResult{Outcome: saga.StepOutcomeCompleted, NextStep: &next}, nil
	}

	if errors.Is(err, context.Canceled) {
		return saga.StepResult{}, err
	}

	switch {
	case errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, extcontractcancellation.ErrRetryableFailure),
		errors.Is(err, commandreceipt.ErrExecutionInProgress):
		retryAt := s.clock.Now().UTC().Add(
			cancellationSagaRetryDelay(
				instance.StepAttemptCount,
				s.retryBaseDelay,
				s.retryMaxDelay,
			),
		)

		reason := boundedCancellationSagaReason(err.Error())

		return saga.StepResult{
			Outcome: saga.StepOutcomeRetry,
			RetryAt: &retryAt,
			Reason:  &reason,
		}, nil

	case errors.Is(err, extcontractcancellation.ErrAmbiguousFailure):
		reason := boundedCancellationSagaReason(err.Error())

		return saga.StepResult{
			Outcome: saga.StepOutcomeReconcile,
			Reason:  &reason,
		}, nil

	default:
		// An unclassified external error is not sufficient evidence for a safe
		// compensation. Stop automatic progress and require reconciliation rather
		// than guessing whether the external side effect happened.
		reason := boundedCancellationSagaReason(err.Error())

		return saga.StepResult{
			Outcome: saga.StepOutcomeReconcile,
			Reason:  &reason,
		}, nil
	}
}

type cancellationExternalAcceptedStep struct {
	financialExecutions repo.FinancialCommandExecutions
	installments        repo.Installment
	charges             repo.InstallmentCharge
	profiles            repo.CustomerProfile
	contract            repo.Contract
	creditAccount       repo.CreditAccount
	clock               clock.Clock
	retryBaseDelay      time.Duration
	retryMaxDelay       time.Duration
	merchantSettlement  MerchantSettlementPlanner
}

var _ saga.TransactionalStep = (*cancellationExternalAcceptedStep)(nil)

// Name returns the saga step name.
func (s *cancellationExternalAcceptedStep) Name() model.SagaStep {
	return contractCancellationExternalAcceptedStep
}

// ExecuteTx applies the successful authoritative synchronous Financial Core result
// to local state. The external call already completed outside this transaction;
// this step only finalizes canceling -> canceled atomically with Saga progress.
func (s *cancellationExternalAcceptedStep) ExecuteTx(
	ctx context.Context,
	tx repo.Tx,
	instance model.SagaInstance,
) (saga.StepResult, error) {
	contractID, err := cancellationSagaContractID(instance)
	if err != nil {
		return saga.StepResult{}, err
	}

	contractQ := s.contract.Tx(tx)
	if err := lockCancellationCustomer(ctx, tx, s.profiles, contractQ, contractID); err != nil {
		return saga.StepResult{}, err
	}
	contractRow, err := contractQ.LockByID(ctx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}

	if contractRow.Status != model.CancelingContractStatus {
		reason := fmt.Sprintf(
			"contract %s is %s while external cancellation acceptance is being recorded",
			contractID,
			contractRow.Status,
		)
		return saga.StepResult{
			Outcome: saga.StepOutcomeReconcile,
			Reason:  &reason,
		}, nil
	}

	receipt, err := committedCancellationReceiptTx(ctx, tx, s.financialExecutions, contractRow)
	if err != nil {
		reason := boundedCancellationSagaReason(err.Error())
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}
	installmentQ := s.installments.Tx(tx)
	rows, err := installmentQ.LockByContractID(ctx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}
	var unpaid uint64
	var count int64
	for _, row := range rows {
		switch row.Status {
		case model.ScheduledInstallmentStatus, model.DueInstallmentStatus, model.OverdueInstallmentStatus:
			if row.PaidAmountMinor != 0 || row.Currency != contractRow.Currency {
				reason := "unpaid installment has unexpected payment or currency evidence"
				return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
			}
			unpaid, err = model.AddAmountMinor(unpaid, row.PrincipalAmountMinor)
			if err != nil {
				return saga.StepResult{}, err
			}
			count++
		case model.PaidInstallmentStatus:
			cash, cashErr := model.AddAmountMinor(row.PrincipalAmountMinor, row.UpfrontAmountMinor)
			if cashErr != nil || row.InstallmentOrder != 1 || receipt.WalletRefund == nil || cash != receipt.WalletRefund.RefundedMinor || row.PaidAmountMinor < cash {
				reason := "paid principal or unrefunded cash prevents complete cancellation"
				return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
			}
		default:
			reason := "unexpected installment state prevents complete cancellation"
			return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
		}
	}
	if unpaid != receipt.DebtAdjustment.PrincipalMinor || count == 0 {
		reason := "unpaid installments do not match committed principal reduction"
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}

	activeClaims, err := installmentQ.HasUnreleasedRepaymentClaims(ctx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}
	if activeClaims {
		reason := "unreleased repayment batch claims prevent local cancellation"
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}
	accountQ := s.creditAccount.Tx(tx)
	account, err := accountQ.LockByID(ctx, contractRow.CreditAccountID)
	if err != nil {
		return saga.StepResult{}, err
	}
	if account.ExposureAmountMinor < receipt.DebtAdjustment.PrincipalMinor {
		reason := fmt.Sprintf("contract %s remaining principal exceeds credit exposure", contractID)
		return saga.StepResult{Outcome: saga.StepOutcomeReconcile, Reason: &reason}, nil
	}

	now := s.clock.Now().UTC()

	// Settlement is canceled first: a worker-held claim writes nothing and
	// retries the whole step, so the contract never becomes canceled while a
	// payout is being executed.
	settlement, err := s.merchantSettlement.CancelForContractTx(ctx, tx, contractID)
	if err != nil {
		return saga.StepResult{}, err
	}

	if settlement.Blocked {
		retryAt := now.Add(cancellationSagaRetryDelay(instance.StepAttemptCount, s.retryBaseDelay, s.retryMaxDelay))
		reason := boundedCancellationSagaReason(settlement.Reason)

		return saga.StepResult{
			Outcome: saga.StepOutcomeRetry,
			RetryAt: &retryAt,
			Reason:  &reason,
		}, nil
	}

	// Financial Core has authoritatively accepted the cancellation, so the
	// remaining principal no longer consumes BNPL capacity. Release it in the
	// same transaction that finalizes the contract and Saga step.
	if contractRow.RemainingPrincipalAmountMinor > 0 {
		// TODO: Define a separate notification contract for credit restoration.
		// When exposure decreases due to contract cancellation or other
		// credit-restoring events, consider notifying the customer.
		// Do not reuse the credit-debited notification for this purpose.
		if _, err = accountQ.ReduceExposureIfSufficient(ctx, account.ID, contractRow.RemainingPrincipalAmountMinor, now); err != nil {
			return saga.StepResult{}, err
		}

		if _, err = accountQ.AppendTransaction(
			ctx,
			account.ID,
			model.ExposureDecreasedCreditTransactionType,
			contractRow.RemainingPrincipalAmountMinor,
			contractRow.Currency,
			model.ContractCanceledCreditTransactionReason,
			model.ContractCreditTransactionReferenceType,
			contractRow.ID.UUID(),
			now,
			now,
		); err != nil {
			return saga.StepResult{}, err
		}
	}

	installmentChargeQ := s.charges.Tx(tx)
	if _, err = installmentChargeQ.CancelUnpaidByContractID(ctx, contractID, now); err != nil {
		return saga.StepResult{}, err
	}
	canceled, err := installmentQ.CancelUnpaidByContractID(ctx, contractID, now)
	if err != nil {
		return saga.StepResult{}, err
	}
	if canceled != count {
		return saga.StepResult{}, fmt.Errorf("cancellation installment count changed under lock")
	}

	if _, err = contractQ.MarkCanceledAfterCancellation(
		ctx,
		contractID,
		now,
		now,
	); err != nil {
		return saga.StepResult{}, err
	}

	return saga.StepResult{Outcome: saga.StepOutcomeCompleted}, nil
}

func (s *cancellationExternalRequestStep) loadContract(
	ctx context.Context,
	instance model.SagaInstance,
) (model.Contract, error) {
	contractID, err := cancellationSagaContractID(instance)
	if err != nil {
		return model.Contract{}, err
	}

	var contractRow model.Contract
	err = s.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		contractQ := s.contract.Conn(conn)
		row, getErr := contractQ.GetByID(ctx, contractID)
		if getErr != nil {
			return getErr
		}

		contractRow = row
		return nil
	})
	return contractRow, err
}

func cancellationSagaContractID(instance model.SagaInstance) (model.ContractID, error) {
	const op = "contractuc.cancellationSagaContractID"

	if instance.SubjectType == nil || strings.TrimSpace(*instance.SubjectType) != contractCancellationSagaSubjectType {
		return model.ContractID{}, fmt.Errorf("%s: contract cancellation saga has invalid subject type", op)
	}

	if instance.SubjectID == nil {
		return model.ContractID{}, fmt.Errorf("%s: contract cancellation saga subject id is required", op)
	}

	contractID, err := model.ParseContractID(strings.TrimSpace(*instance.SubjectID))
	if err != nil {
		return model.ContractID{}, fmt.Errorf("%s: contract cancellation saga subject id is invalid: %w", op, err)
	}

	if contractID.IsZero() {
		return model.ContractID{}, fmt.Errorf("%s: contract cancellation saga subject id must not be nil", op)
	}

	return contractID, nil
}

func cancellationSagaRetryDelay(
	attemptCount int,
	base time.Duration,
	max time.Duration,
) time.Duration {
	if attemptCount < 1 {
		attemptCount = 1
	}

	delay := base
	for i := 1; i < attemptCount; i++ {
		if delay >= max/2 {
			return max
		}

		delay *= 2
	}

	if delay > max {
		return max
	}

	return delay
}

func boundedCancellationSagaReason(value string) string {
	const maxReasonLength = 2048
	value = strings.TrimSpace(value)
	if value == "" {
		value = "unknown cancellation saga failure"
	}

	if len(value) > maxReasonLength {
		value = value[:maxReasonLength]
	}

	return value
}

// Cancellation replays read existing state without locking an existing Saga
// under a customer lock, so Saga steps acquire customer before Contract.
func lockCancellationCustomer(ctx context.Context, tx repo.Tx, profiles repo.CustomerProfile, contracts repo.ContractTxQueryer, id model.ContractID) error {
	contract, err := contracts.GetByID(ctx, id)
	if err != nil {
		return err
	}

	profileQ := profiles.Tx(tx)
	_, err = profileQ.LockByID(ctx, contract.CustomerID)

	return err
}

// cancellationCorrelationContext preserves the original durable cancellation
// correlation unless a valid explicit caller correlation takes precedence.
func cancellationCorrelationContext(ctx context.Context, persisted *string, fallback string) context.Context {
	if strings.TrimSpace(trace.CorrelationID(ctx)) != "" && !trace.IsWorkerGeneratedCorrelationID(ctx) {
		return ctx
	}

	if persisted != nil && strings.TrimSpace(*persisted) != "" {
		return trace.WithCorrelationID(ctx, *persisted)
	}

	return trace.WithCorrelationID(ctx, fallback)
}
