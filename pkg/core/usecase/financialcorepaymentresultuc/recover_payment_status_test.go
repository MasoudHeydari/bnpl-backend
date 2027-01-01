package financialcorepaymentresultuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestRecoverCheckoutPaymentStatusUsesOneAuthoritativeQuery(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		upstream extcheckoutpayment.PaymentStatus
		local    model.FinancialPaymentResultStatus
		result   ProcessResult
	}{
		{"failed", extcheckoutpayment.FailedPaymentStatus, model.FailedFinancialPaymentResultStatus, ProcessResultFailureRecorded},
		{"canceled", extcheckoutpayment.CanceledPaymentStatus, model.CanceledFinancialPaymentResultStatus, ProcessResultCancellationRecorded},
		{"requires action", extcheckoutpayment.RequiresActionPaymentStatus, "", ""},
		{"processing", extcheckoutpayment.ProcessingPaymentStatus, "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			now := time.Unix(100, 0).UTC()
			contractID := model.ContractID(uuid.New())
			intent := "financial-intent"
			session := "financial-session"
			attempt := model.PaymentAttempt{
				ID:                        model.PaymentAttemptID(uuid.New()),
				ContractID:                contractID,
				Purpose:                   model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
				State:                     model.SubmittedPaymentAttemptState,
				FinancialPaymentIntentID:  &intent,
				FinancialPaymentSessionID: &session,
			}
			contract := model.Contract{
				ID:                        contractID,
				Status:                    model.PaymentPendingContractStatus,
				FinancialPaymentIntentID:  &intent,
				FinancialInvoiceID:        stringPtr("financial-invoice"),
				FinancialPaymentSessionID: &session,
			}
			pool := mock.NewPool(t)
			conn := mock.NewConn(t)
			tx := mock.NewTx(t)
			attemptRepo := mock.NewPaymentAttempt(t)
			attemptCQ := mock.NewPaymentAttemptConnQueryer(t)
			attemptTQ := mock.NewPaymentAttemptTxQueryer(t)
			contractRepo := mock.NewContract(t)
			contractCQ := mock.NewContractConnQueryer(t)
			checkout := mock.NewCheckoutPaymentClient(t)
			observer := mock.NewFinancialCorePaymentResultObserver(t)
			events := mock.NewInbox(t)
			outbox := mock.NewOutbox(t)
			terminal := test.result != ""
			connections, transactions := 2, 1
			if terminal {
				connections++
				transactions++
			}

			pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
				return handler(ctx, conn)
			}).Times(connections)
			conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
				return handler(ctx, tx)
			}).Times(transactions)

			attemptRepo.EXPECT().Tx(tx).Return(attemptTQ).Once()
			attemptTQ.EXPECT().LockByID(ctx, attempt.ID).Return(attempt, nil).Once()
			attemptRepo.EXPECT().Conn(conn).Return(attemptCQ).Once()
			attemptCQ.EXPECT().GetByFinancialPaymentIntentID(ctx, intent).Return(attempt, nil).Once()
			contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
			contractCQ.EXPECT().GetByID(ctx, contractID).Return(contract, nil).Once()
			version := int64(1)
			checkout.EXPECT().GetPaymentStatus(ctx, extcheckoutpayment.GetPaymentStatusInput{
				SourceType:      financialCoreBNPLContractType,
				SourceID:        contractID.String(),
				SourceVersion:   &version,
				PaymentIntentID: intent,
			}).Return(extcheckoutpayment.GetPaymentStatusResult{
				PaymentIntentID: intent,
				Status:          test.upstream,
			}, nil).Once()

			eventID := paymentStatusRecoveryEventID(attempt.ID, 1)
			observer.EXPECT().ResultReceived(ctx, eventID, contractID, model.FinancialPaymentResultStatus("")).Once()
			observer.EXPECT().ResultValidated(ctx, eventID, contractID, model.FinancialPaymentResultStatus("")).Once()
			if terminal {
				inboxQ := mock.NewInboxTxQueryer(t)
				outboxQ := mock.NewOutboxTxQueryer(t)
				contractQ := mock.NewContractTxQueryer(t)
				inboxID := model.InboxID(uuid.New())
				observer.EXPECT().ApplicationStarted(ctx, eventID, contractID).Once()
				observer.EXPECT().TerminalFailure(ctx, eventID, contractID, test.local).Once()
				events.EXPECT().Tx(tx).Return(inboxQ).Once()
				outbox.EXPECT().Tx(tx).Return(outboxQ).Once()
				inboxQ.EXPECT().AcquireForProcessing(ctx, testifymock.Anything, now).
					Return(model.Inbox{ID: inboxID, Status: model.ReceivedInboxStatus}, model.InboxAcquireNew, nil).Once()
				inboxQ.EXPECT().MarkProcessed(ctx, inboxID, now, now).Return(model.Inbox{}, nil).Once()
				attemptRepo.EXPECT().Tx(tx).Return(attemptTQ).Once()
				attemptTQ.EXPECT().GetByFinancialPaymentIntentIDWithItems(ctx, intent).Return(attempt, nil).Once()
				contractRepo.EXPECT().Tx(tx).Return(contractQ).Once()
				contractQ.EXPECT().LockByID(ctx, contractID).Return(contract, nil).Once()
				attemptTQ.EXPECT().LockByIDWithItems(ctx, attempt.ID).Return(attempt, nil).Once()
				attemptTQ.EXPECT().EnrichFinancialPaymentIdentityIfAbsent(
					ctx,
					attempt.ID,
					intent,
					&session,
					(*string)(nil),
					now,
				).Return(attempt, nil).Once()

				if test.local == model.CanceledFinancialPaymentResultStatus {
					attemptTQ.EXPECT().MarkCanceled(ctx, attempt.ID, (*string)(nil), now, now).Return(attempt, nil).Once()
				} else {
					attemptTQ.EXPECT().MarkFailed(ctx, attempt.ID, "unknown", now, now).Return(attempt, nil).Once()
				}

				outboxQ.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Once()
			}

			uc := &UseCase{
				pool:                  pool,
				contract:              contractRepo,
				paymentAttempt:        attemptRepo,
				inbox:                 events,
				outbox:                outbox,
				clock:                 adapterclock.NewFixed(now, time.UTC),
				checkoutPaymentClient: checkout,
				checkoutSessionUC:     noopCheckoutSessionPaymentHook{},
				observer:              observer,
				businessMetrics:       metricsnoop.New(),
				idGenerator:           testIDGenerator{},
				fingerprintHasher:     testFingerprintHasher(),
				auditDestination:      testAuditDestination,
			}
			out, err := uc.RecoverByGetPaymentStatus(ctx, RecoverByGetPaymentStatusInput{PaymentAttemptID: attempt.ID})
			if !terminal {
				require.ErrorIs(t, err, ErrPaymentStillInFlight)
				require.True(t, out.StillInFlight)
				require.Empty(t, out.PaymentStatus)

				return
			}

			require.NoError(t, err)
			require.Equal(t, test.local, out.PaymentStatus)
			require.Equal(t, test.result, out.Result)
			require.False(t, out.StillInFlight)
		})
	}
}
