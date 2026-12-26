//go:build e2e && development

package e2e_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	errorreportingnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/errorreporting/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentresult"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestE2E_EarlyPaymentResultReplaysAcrossKafkaConsumerRestart(t *testing.T) {
	broker := startEarlyPaymentBroker(t)
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)
	h.fc.setPaymentLostAfterCommit()
	_, _ = h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))

	session := h.querySession(seed.Session.ID)
	require.NotNil(t, session.ContractID)
	before := h.queryContractBySession(session)
	attempt := h.queryCheckoutPaymentAttempt(before.ID)
	require.Nil(t, attempt.FinancialPaymentIntentID)
	require.Nil(t, before.FinancialPaymentIntentID)
	require.NotEqual(t, model.ActiveContractStatus, before.Status)

	keys := h.fc.committedPaymentKeys()
	require.Len(t, keys, 1, "Financial Core must have committed before BNPL receives the reply")
	fcResult, ok := h.fc.committedPaymentByKey(keys[0])
	require.True(t, ok)
	require.NotEmpty(t, fcResult.PaymentIntentID)
	h.fc.setPaymentAuthoritativeSucceeded(fcResult.PaymentIntentID, attempt.AmountMinor, fcResult.Currency, h.clock.Now())

	eventID := uuid.NewString()
	message := earlyPaymentResultMessage(t, h, broker.inputTopic, eventID, attempt, fcResult)
	require.NoError(t, broker.producer.Publish(h.ctx, broker.inputTopic, message))

	registry, err := consumers.NewRegistry(h.logger, errorreportingnoop.New())
	require.NoError(t, err)
	handler := paymentresult.New(h.PaymentResult, h.logger)
	require.NoError(t, registry.Register(broker.inputTopic, handler.Handle))

	firstDeliveries, stopFirst := broker.subscribe(t, registry.Handle)
	first := awaitEarlyPaymentDelivery(t, firstDeliveries)
	second := awaitEarlyPaymentDelivery(t, firstDeliveries)
	for _, delivery := range []earlyPaymentDelivery{first, second} {
		require.True(t, cerr.IsCode(delivery.err, cerr.CodeResourceNotFound), "expected missing persisted intent: %v", delivery.err)
		require.False(t, messaging.IsNonRetryable(delivery.err))
		require.EqualValues(t, 0, delivery.message.Partition)
		require.EqualValues(t, 0, delivery.message.Offset)
		require.Equal(t, message.Value, delivery.message.Value)
	}

	stopFirst()
	require.EqualValues(t, -1, broker.committedOffset(t), "retryable delivery must leave the broker offset uncommitted")
	broker.assertNoQuarantine(t)
	_, inboxCount := h.inboxStatus("financial-core", eventID)
	require.Zero(t, inboxCount, "unresolved correlation must not become a terminal inbox result")

	// Retry the existing checkout saga and persist the same-key Financial Core
	// response while no consumer is running. Nothing republishes the event.
	h.fc.setPaymentSuccess()
	h.driveSagaUntilIdle(h.findSagaID(seed.Session.ID))
	recovered := h.queryCheckoutPaymentAttempt(before.ID)
	require.NotNil(t, recovered.FinancialPaymentIntentID)
	require.Equal(t, fcResult.PaymentIntentID, *recovered.FinancialPaymentIntentID)
	require.Equal(t, []string{keys[0]}, h.fc.committedPaymentKeys())

	resumedDeliveries, stopResumed := broker.subscribe(t, registry.Handle)
	processed := awaitEarlyPaymentDelivery(t, resumedDeliveries)
	require.NoError(t, processed.err)
	require.Equal(t, first.message.Offset, processed.message.Offset)
	require.Equal(t, message.Value, processed.message.Value)
	assertEarlyPaymentAppliedOnce(t, h, seed.Session.ID, attempt, eventID)

	// A byte-identical duplicate at the next broker offset must also be
	// acknowledged without repeating a single financial consequence.
	require.NoError(t, broker.producer.Publish(h.ctx, broker.inputTopic, message))
	duplicate := awaitEarlyPaymentDelivery(t, resumedDeliveries)
	require.NoError(t, duplicate.err)
	require.Equal(t, processed.message.Offset+1, duplicate.message.Offset)
	require.Equal(t, message.Value, duplicate.message.Value)
	stopResumed()
	require.Equal(t, duplicate.message.Offset+1, broker.committedOffset(t))
	broker.assertNoQuarantine(t)
	assertEarlyPaymentAppliedOnce(t, h, seed.Session.ID, attempt, eventID)
}

func earlyPaymentResultMessage(
	t *testing.T,
	h *confirmSagaHarness,
	topic string,
	eventID string,
	attempt model.PaymentAttempt,
	result extcheckoutpayment.CreateCheckoutPaymentResult,
) messaging.Message {
	t.Helper()

	payload, err := json.Marshal(paymentresult.FinancialCorePaymentResultMessage{
		EventID:          eventID,
		EventType:        "financial_core.payment_result.v1",
		EventVersion:     "1",
		OccurredAt:       h.clock.Now().UTC(),
		SourceService:    "financial-core",
		SourceType:       paymentresult.SourceTypeBNPLContract,
		SourceID:         attempt.ContractID.String(),
		PaymentPurpose:   model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		ContractID:       &attempt.ContractID,
		InstallmentID:    &attempt.InstallmentID,
		InvoiceID:        result.InvoiceID,
		PaymentIntentID:  result.PaymentIntentID,
		PaymentAttemptID: result.PaymentAttemptID,
		PaymentSessionID: result.PaymentSessionID,
		Status:           paymentresult.SucceededStatus,
		PaidAmountMinor:  attempt.AmountMinor,
		Currency:         result.Currency,
		PaidAt:           h.clock.Now().UTC(),
	})
	require.NoError(t, err)

	return messaging.Message{Topic: topic, Key: []byte(result.PaymentIntentID), Value: payload}
}

func assertEarlyPaymentAppliedOnce(
	t *testing.T,
	h *confirmSagaHarness,
	sessionID model.CheckoutSessionID,
	attempt model.PaymentAttempt,
	eventID string,
) {
	t.Helper()

	session := h.querySession(sessionID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)
	contract := h.queryContractBySession(session)
	require.Equal(t, model.ActiveContractStatus, contract.Status)
	finished := h.listCheckoutPaymentAttempts(contract.ID)
	require.Len(t, finished, 1)
	require.Equal(t, attempt.ID, finished[0].ID)
	require.Equal(t, model.SucceededPaymentAttemptState, finished[0].State)

	paidCount, paidAmount := h.countPaidInstallments(contract.ID)
	require.Equal(t, 1, paidCount)
	require.Equal(t, int64(attempt.AmountMinor), paidAmount)
	exposureCount, exposureAmount := h.countExposureIncreases(contract.ID)
	require.Equal(t, 1, exposureCount)
	require.Positive(t, exposureAmount)

	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeVerifyPending, session.PublicToken.String()))

	inboxStatus, processedRows := h.inboxStatus("financial-core", eventID)
	require.Equal(t, "processed", inboxStatus)
	require.Equal(t, 1, processedRows, "an event must have exactly one durable inbox record")
}
