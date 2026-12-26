package financialcorepaymentresultuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/mock/financialcorepaymentresultucmock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestFinishCheckoutTerminalPaymentResult_PointFailureTerminatesPurchase(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-time.Minute)
	contractID := model.ContractID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	inboxID := model.InboxID(uuid.New())
	sessionID := model.CheckoutSessionID(uuid.New())
	intentID := "intent-point-1"
	paymentSessionID := "session-point-1"
	attempt := model.PaymentAttempt{
		ID: attemptID, ContractID: contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.SubmittedPaymentAttemptState, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}
	contractRow := model.Contract{
		ID: contractID, Status: model.PaymentPendingContractStatus,
		PointCheckoutSessionID: &sessionID, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}

	tx := mock.NewTx(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptQ := mock.NewPaymentAttemptTxQueryer(t)
	contractRepo := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	inboxQ := mock.NewInboxTxQueryer(t)
	outboxQ := mock.NewOutboxTxQueryer(t)
	hook := financialcorepaymentresultucmock.NewCheckoutSessionPaymentHook(t)

	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptQ).Once()
	paymentAttemptQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intentID).Return(attempt, nil).Once()
	contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	paymentAttemptQ.EXPECT().LockByIDWithItems(ctx, attemptID).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().EnrichFinancialPaymentIdentityIfAbsent(
		ctx, attemptID, intentID, &paymentSessionID, (*string)(nil), now,
	).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().MarkFailed(ctx, attemptID, "unknown", occurredAt, now).Return(attempt, nil).Once()
	outboxQ.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Once()
	hook.EXPECT().ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, contractID, now).Return(nil).Once()
	inboxQ.EXPECT().MarkProcessed(ctx, inboxID, now, now).
		Return(model.Inbox{ID: inboxID, Status: model.ProcessedInboxStatus}, nil).Once()

	uc := &UseCase{
		paymentAttempt: paymentAttemptRepo, contract: contractRepo, checkoutSessionUC: hook,
		idGenerator: testIDGenerator{value: "audit-event-point"}, auditDestination: testAuditDestination,
	}
	var output ProcessOutput
	err := uc.finishCheckoutTerminalPaymentResult(
		ctx, tx, inboxQ, outboxQ, inboxID,
		ProcessInput{
			EventID: "fc-evt-point", EventType: "payment.result", EventVersion: "1",
			SourceService: "financial-core", ContractID: contractID, PaymentIntentID: intentID,
			PaymentSessionID: paymentSessionID, PaymentStatus: model.FailedFinancialPaymentResultStatus,
			EventOccurredAt: occurredAt,
		},
		now, ProcessResultFailureRecorded, &output,
	)
	require.NoError(t, err)
	require.Equal(t, ProcessResultFailureRecorded, output.Result)
}

func TestFinishCheckoutTerminalPaymentResult_PointCanceledTerminatesPurchase(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-time.Minute)
	contractID := model.ContractID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	inboxID := model.InboxID(uuid.New())
	sessionID := model.CheckoutSessionID(uuid.New())
	intentID := "intent-point-cancel"
	paymentSessionID := "session-point-cancel"
	attempt := model.PaymentAttempt{
		ID: attemptID, ContractID: contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.SubmittedPaymentAttemptState, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}
	contractRow := model.Contract{
		ID: contractID, Status: model.PaymentPendingContractStatus,
		PointCheckoutSessionID: &sessionID, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}

	tx := mock.NewTx(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptQ := mock.NewPaymentAttemptTxQueryer(t)
	contractRepo := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	inboxQ := mock.NewInboxTxQueryer(t)
	outboxQ := mock.NewOutboxTxQueryer(t)
	hook := financialcorepaymentresultucmock.NewCheckoutSessionPaymentHook(t)

	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptQ).Once()
	paymentAttemptQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intentID).Return(attempt, nil).Once()
	contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	paymentAttemptQ.EXPECT().LockByIDWithItems(ctx, attemptID).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().EnrichFinancialPaymentIdentityIfAbsent(
		ctx, attemptID, intentID, &paymentSessionID, (*string)(nil), now,
	).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().MarkCanceled(ctx, attemptID, (*string)(nil), occurredAt, now).Return(attempt, nil).Once()
	outboxQ.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Once()
	hook.EXPECT().ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, contractID, now).Return(nil).Once()
	inboxQ.EXPECT().MarkProcessed(ctx, inboxID, now, now).
		Return(model.Inbox{ID: inboxID, Status: model.ProcessedInboxStatus}, nil).Once()

	uc := &UseCase{
		paymentAttempt: paymentAttemptRepo, contract: contractRepo, checkoutSessionUC: hook,
		idGenerator: testIDGenerator{value: "audit-event-point-cancel"}, auditDestination: testAuditDestination,
	}
	var output ProcessOutput
	err := uc.finishCheckoutTerminalPaymentResult(
		ctx, tx, inboxQ, outboxQ, inboxID,
		ProcessInput{
			EventID: "fc-evt-point-cancel", EventType: "payment.result", EventVersion: "1",
			SourceService: "financial-core", ContractID: contractID, PaymentIntentID: intentID,
			PaymentSessionID: paymentSessionID, PaymentStatus: model.CanceledFinancialPaymentResultStatus,
			EventOccurredAt: occurredAt,
		},
		now, ProcessResultCancellationRecorded, &output,
	)
	require.NoError(t, err)
	require.Equal(t, ProcessResultCancellationRecorded, output.Result)
}

func TestFinishCheckoutTerminalPaymentResult_DuplicatePointFailureIsIdempotent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-time.Minute)
	contractID := model.ContractID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	inboxID := model.InboxID(uuid.New())
	sessionID := model.CheckoutSessionID(uuid.New())
	intentID := "intent-point-dup"
	paymentSessionID := "session-point-dup"
	attempt := model.PaymentAttempt{
		ID: attemptID, ContractID: contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID, FinancialOutcomeResolved: true,
	}
	contractRow := model.Contract{
		ID: contractID, Status: model.CanceledContractStatus,
		PointCheckoutSessionID: &sessionID, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}

	tx := mock.NewTx(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptQ := mock.NewPaymentAttemptTxQueryer(t)
	contractRepo := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	inboxQ := mock.NewInboxTxQueryer(t)
	outboxQ := mock.NewOutboxTxQueryer(t)
	hook := financialcorepaymentresultucmock.NewCheckoutSessionPaymentHook(t)

	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptQ).Once()
	paymentAttemptQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intentID).Return(attempt, nil).Once()
	contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	paymentAttemptQ.EXPECT().LockByIDWithItems(ctx, attemptID).Return(attempt, nil).Once()
	hook.EXPECT().ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, contractID, now).Return(nil).Once()
	inboxQ.EXPECT().MarkProcessed(ctx, inboxID, now, now).
		Return(model.Inbox{ID: inboxID, Status: model.ProcessedInboxStatus}, nil).Once()

	uc := &UseCase{
		paymentAttempt: paymentAttemptRepo, contract: contractRepo, checkoutSessionUC: hook,
		idGenerator: testIDGenerator{value: "audit-event-point-dup"}, auditDestination: testAuditDestination,
	}
	var output ProcessOutput
	err := uc.finishCheckoutTerminalPaymentResult(
		ctx, tx, inboxQ, outboxQ, inboxID,
		ProcessInput{
			EventID: "fc-evt-point-dup", EventType: "payment.result", EventVersion: "1",
			SourceService: "financial-core", ContractID: contractID, PaymentIntentID: intentID,
			PaymentSessionID: paymentSessionID, PaymentStatus: model.FailedFinancialPaymentResultStatus,
			EventOccurredAt: occurredAt,
		},
		now, ProcessResultFailureRecorded, &output,
	)
	require.NoError(t, err)
	require.Equal(t, ProcessResultEventAlreadyProcessed, output.Result)
}

func TestFinishCheckoutTerminalPaymentResult_OutletFailureStillReopens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-time.Minute)
	contractID := model.ContractID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	inboxID := model.InboxID(uuid.New())
	intentID := "intent-outlet-1"
	paymentSessionID := "session-outlet-1"
	attempt := model.PaymentAttempt{
		ID: attemptID, ContractID: contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.SubmittedPaymentAttemptState, FinancialPaymentIntentID: &intentID,
		FinancialPaymentSessionID: &paymentSessionID,
	}
	contractRow := model.Contract{
		ID: contractID, Status: model.PaymentPendingContractStatus,
		FinancialPaymentIntentID: &intentID, FinancialPaymentSessionID: &paymentSessionID,
	}

	tx := mock.NewTx(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptQ := mock.NewPaymentAttemptTxQueryer(t)
	contractRepo := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	inboxQ := mock.NewInboxTxQueryer(t)
	outboxQ := mock.NewOutboxTxQueryer(t)
	hook := financialcorepaymentresultucmock.NewCheckoutSessionPaymentHook(t)

	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptQ).Once()
	paymentAttemptQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intentID).Return(attempt, nil).Once()
	contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	paymentAttemptQ.EXPECT().LockByIDWithItems(ctx, attemptID).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().EnrichFinancialPaymentIdentityIfAbsent(
		ctx, attemptID, intentID, &paymentSessionID, (*string)(nil), now,
	).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().MarkFailed(ctx, attemptID, "unknown", occurredAt, now).Return(attempt, nil).Once()
	outboxQ.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Once()
	hook.EXPECT().ApplyPaymentRetryableFailure(ctx, tx, contractID, now).Return(nil).Once()
	inboxQ.EXPECT().MarkProcessed(ctx, inboxID, now, now).
		Return(model.Inbox{ID: inboxID, Status: model.ProcessedInboxStatus}, nil).Once()

	uc := &UseCase{
		paymentAttempt: paymentAttemptRepo, contract: contractRepo, checkoutSessionUC: hook,
		idGenerator: testIDGenerator{value: "audit-event-outlet"}, auditDestination: testAuditDestination,
	}
	var output ProcessOutput
	err := uc.finishCheckoutTerminalPaymentResult(
		ctx, tx, inboxQ, outboxQ, inboxID,
		ProcessInput{
			EventID: "fc-evt-outlet", EventType: "payment.result", EventVersion: "1",
			SourceService: "financial-core", ContractID: contractID, PaymentIntentID: intentID,
			PaymentSessionID: paymentSessionID, PaymentStatus: model.FailedFinancialPaymentResultStatus,
			EventOccurredAt: occurredAt,
		},
		now, ProcessResultFailureRecorded, &output,
	)
	require.NoError(t, err)
}

func TestProcessSucceededCheckoutPaymentResult_PointSuccessAfterFailedAttemptRequiresReconciliation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-time.Minute)
	contractID := model.ContractID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	inboxID := model.InboxID(uuid.New())
	sessionID := model.CheckoutSessionID(uuid.New())
	intentID := "intent-point-late-success"
	paymentSessionID := "session-point-late-success"
	invoiceID := "invoice-point-late-success"
	attempt := model.PaymentAttempt{
		ID: attemptID, ContractID: contractID,
		Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		State:   model.FailedPaymentAttemptState, AmountMinor: 100, Currency: model.IRRCurrency,
		FinancialPaymentIntentID: &intentID, FinancialPaymentSessionID: &paymentSessionID,
		FinancialOutcomeResolved: true,
	}
	contractRow := model.Contract{
		ID: contractID, Status: model.CanceledContractStatus,
		PointCheckoutSessionID: &sessionID, PayableNowAmountMinor: 100, Currency: model.IRRCurrency,
		FinancialPaymentIntentID: &intentID, FinancialPaymentSessionID: &paymentSessionID,
		FinancialInvoiceID: &invoiceID,
	}

	tx := mock.NewTx(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptQ := mock.NewPaymentAttemptTxQueryer(t)
	contractRepo := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	inboxQ := mock.NewInboxTxQueryer(t)
	outboxQ := mock.NewOutboxTxQueryer(t)

	contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptQ).Once()
	paymentAttemptQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intentID).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().LockByIDWithItems(ctx, attemptID).Return(attempt, nil).Once()
	paymentAttemptQ.EXPECT().RecordTerminalCheckoutSuccessEvidence(ctx, attemptID, occurredAt, now).Return(nil).Once()
	paymentAttemptQ.EXPECT().LockByID(ctx, attemptID).Return(attempt, nil).Once()
	inboxQ.EXPECT().MarkReconciliationRequired(
		ctx, inboxID, testifymock.Anything, (*string)(nil), now, now,
	).Return(model.Inbox{ID: inboxID, Status: model.ReconciliationRequiredInboxStatus}, nil).Once()
	outboxQ.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Twice()

	uc := &UseCase{
		paymentAttempt: paymentAttemptRepo, contract: contractRepo,
		idGenerator:                          testIDGenerator{value: "audit-event-point-late-success"},
		auditDestination:                     testAuditDestination,
		paymentApplicationResultsDestination: testPaymentApplicationResultsDestination,
	}
	var output ProcessOutput
	err := uc.processSucceededCheckoutPaymentResult(
		ctx, tx, inboxQ, outboxQ,
		model.Inbox{ID: inboxID},
		ProcessInput{
			EventID: "fc-evt-point-late-success", EventType: "payment.result", EventVersion: "1",
			SourceService: "financial-core", ContractID: contractID, PaymentIntentID: intentID,
			PaymentSessionID: paymentSessionID, InvoiceID: invoiceID,
			PaymentStatus:   model.SucceededFinancialPaymentResultStatus,
			PaidAmountMinor: 100, Currency: model.IRRCurrency, PaidAt: occurredAt,
			EventOccurredAt: occurredAt,
		},
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		now, &output,
	)
	require.NoError(t, err)
	require.Equal(t, ProcessResultReconciliationRequired, output.Result)
}
