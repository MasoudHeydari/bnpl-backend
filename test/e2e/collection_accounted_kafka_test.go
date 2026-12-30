//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_CollectionAccountedKafkaAndPolling(t *testing.T) {
	fx := activateCollectionPurchase(t)
	broker := startEarlyPaymentBroker(t)
	// The same application registry and real broker subscriber are used. The
	// isolated topic is injected only because this is a disposable broker.
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = broker.inputTopic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = broker.inputTopic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()
	var installment model.InstallmentID
	var principal, before uint64
	var account uuid.UUID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches/" + created.Data.ID.String() + "/start", headers: auth, status: http.StatusAccepted})
	result, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NoError(t, fx.fc.SetCollectionOutcome(result.CollectionPaymentID, extcollection.AccountingPending))
	payload, err := json.Marshal(map[string]any{"snapshot_id": result.CollectionPaymentID, "snapshot_revision": result.SnapshotRevision, "payment_intent_id": result.PaymentIntentID, "payment_attempt_id": result.PaymentAttemptID, "journal_entry_id": uuid.NewString(), "amount_minor": principal, "currency": "IRR"})
	require.NoError(t, err)
	msg := messaging.Message{Value: payload, Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}}
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	first := awaitEarlyPaymentDelivery(t, deliveries)
	require.Error(t, first.err, "notification must not authorize application while FC accounting is pending")
	require.False(t, messaging.IsNonRetryable(first.err))
	var settlements, claims int
	var exposure uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
	require.Zero(t, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	require.Equal(t, before, exposure)
	require.NoError(t, fx.fc.SetCollectionOutcome(result.CollectionPaymentID, extcollection.Succeeded))
	// Broker redelivery must apply the exact existing obligation after the
	// dependency recovers; the first event was not acknowledged as success.
	for i := 0; i < 20; i++ {
		delivery := awaitEarlyPaymentDelivery(t, deliveries)
		if delivery.err == nil {
			break
		}
		if i == 19 {
			t.Fatalf("accounting wake-up did not recover: %v", delivery.err)
		}
	}
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	// Same and distinct event IDs, after polling, must not duplicate effects.
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	msg.Headers["x-event-id"] = []byte(uuid.NewString())
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 3 }, 10*time.Second, 100*time.Millisecond)
	broker.assertNoQuarantine(t)

	// Reject mismatched evidence through the real consumer quarantine path,
	// including a conflicting payload using an already delivered event ID.
	// These are distinct broker messages, not decoder-only substitutes.
	for _, tc := range []struct {
		name        string
		header      string
		value       []byte
		field       string
		replacement any
	}{
		{name: "missing event type", header: "x-event-type"},
		{name: "invalid event id", header: "x-event-id", value: []byte("invalid")},
		{name: "missing event id", header: "x-event-id"},
		{name: "malformed payload", value: []byte("{")},
		{name: "wrong amount", field: "amount_minor", replacement: principal + 1},
		{name: "wrong currency", field: "currency", replacement: "USD"},
		{name: "wrong snapshot revision", field: "snapshot_revision", replacement: result.SnapshotRevision + 1},
		{name: "wrong intent", field: "payment_intent_id", replacement: uuid.NewString()},
		{name: "wrong attempt", field: "payment_attempt_id", replacement: uuid.NewString()},
		{name: "invalid journal locator", field: "journal_entry_id", replacement: uuid.Nil.String()},
		{name: "same event with different valid journal locator", field: "journal_entry_id", replacement: uuid.NewString()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := messaging.Message{Headers: map[string][]byte{"x-event-id": msg.Headers["x-event-id"], "x-event-type": msg.Headers["x-event-type"]}, Value: msg.Value}
			if tc.header != "" {
				if tc.value == nil {
					delete(broken.Headers, tc.header)
				} else {
					broken.Headers[tc.header] = tc.value
				}
			} else if tc.field != "" {
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(msg.Value, &fields))
				fields[tc.field], err = json.Marshal(tc.replacement)
				require.NoError(t, err)
				broken.Value, err = json.Marshal(fields)
				require.NoError(t, err)
			} else {
				broken.Value = tc.value
			}
			require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, broken))
			delivery := awaitEarlyPaymentDelivery(t, deliveries)
			require.Error(t, delivery.err)
			require.True(t, messaging.IsNonRetryable(delivery.err))
		})
	}
	// Other event types share the FC topic but cannot authorize Collection.
	other := messaging.Message{Headers: map[string][]byte{"x-event-type": []byte("financial.unrelated.v1")}, Value: []byte("{}")}
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, other))
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 15 }, 10*time.Second, 100*time.Millisecond)
	client, err := sarama.NewClient([]string{broker.addr}, sarama.NewConfig())
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Close()) }()
	end, err := client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 11, end, "all invalid messages must reach durable quarantine before acknowledgement")
	var durableConflicts int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_inbox_conflicts WHERE source_service='financial-core' AND event_id=$1 AND failure_code='event_identity_payload_mismatch' AND existing_payload_fingerprint<>incoming_payload_fingerprint`, string(msg.Headers["x-event-id"])).Scan(&durableConflicts))
	require.GreaterOrEqual(t, durableConflicts, 5)
	var storedJournal, receivedStatus string
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT payload->>'journal_entry_id',status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, string(msg.Headers["x-event-id"])).Scan(&storedJournal, &receivedStatus))
	var original map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(msg.Value, &original))
	var originalJournal string
	require.NoError(t, json.Unmarshal(original["journal_entry_id"], &originalJournal))
	require.Equal(t, originalJournal, storedJournal)
	require.Equal(t, "processed", receivedStatus)

	// A restarted consumer resumes the same group offset. New exact evidence
	// still reconciles safely after both the quarantine and the restart.
	stop()
	deliveries, stop = broker.subscribe(t, registry.Handle)
	defer stop()
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 16 }, 10*time.Second, 100*time.Millisecond)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&claims))
	require.Zero(t, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	// A new event identity must still be compared with authoritative economics,
	// not merely rejected because an earlier event used a different payload.
	for _, tc := range []struct {
		field       string
		replacement any
	}{
		{"amount_minor", principal + 1},
		{"currency", "EUR"},
		{"snapshot_revision", result.SnapshotRevision + 1},
		{"payment_intent_id", uuid.NewString()},
		{"payment_attempt_id", uuid.NewString()},
	} {
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(msg.Value, &fields))
		fields[tc.field], err = json.Marshal(tc.replacement)
		require.NoError(t, err)
		data, err := json.Marshal(fields)
		require.NoError(t, err)
		eventID := uuid.NewString()
		broken := messaging.Message{Value: data, Headers: map[string][]byte{"x-event-id": []byte(eventID), "x-event-type": []byte(collectionaccounted.EventType)}}
		require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, broken))
		require.True(t, messaging.IsNonRetryable(awaitEarlyPaymentDelivery(t, deliveries).err), tc.field)
		var failed string
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, eventID).Scan(&failed))
		require.Equal(t, "failed", failed)
	}
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 21 }, 10*time.Second, 100*time.Millisecond)
	end, err = client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 16, end)

	// True PostgreSQL contention: an independent transaction prevents the
	// consumer from accessing Inbox. It must return retryable, leave the
	// offset uncommitted, and recover after releasing the lock.
	stop()
	lock, err := fx.db.Begin(fx.ctx)
	require.NoError(t, err)
	defer lock.Rollback(fx.ctx)
	_, err = lock.Exec(fx.ctx, `LOCK TABLE bnpl.integration_inbox IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	deliveries, stop = broker.subscribe(t, func(ctx context.Context, m messaging.Message) error {
		bounded, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return registry.Handle(bounded, m)
	})
	defer stop()
	msg.Headers["x-event-id"] = []byte(uuid.NewString())
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	dbFailure := awaitEarlyPaymentDelivery(t, deliveries).err
	require.Error(t, dbFailure)
	require.False(t, messaging.IsNonRetryable(dbFailure))
	require.EqualValues(t, 21, broker.committedOffset(t))
	require.NoError(t, lock.Rollback(fx.ctx))
	for i := 0; i < 20; i++ {
		if delivery := awaitEarlyPaymentDelivery(t, deliveries); delivery.err == nil {
			break
		} else if i == 19 {
			t.Fatalf("database contention did not recover: %v", delivery.err)
		}
	}
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 22 }, 10*time.Second, 100*time.Millisecond)

	// Unknown snapshot at the end of the partition: this may be an early
	// visibility race, so no success/quarantine ACK and no financial effect.
	var unknown map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(msg.Value, &unknown))
	unknown["snapshot_id"], err = json.Marshal(uuid.NewString())
	require.NoError(t, err)
	unknownPayload, err := json.Marshal(unknown)
	require.NoError(t, err)
	unknownID := uuid.NewString()
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, messaging.Message{Value: unknownPayload, Headers: map[string][]byte{"x-event-id": []byte(unknownID), "x-event-type": []byte(collectionaccounted.EventType)}}))
	unknownErr := awaitEarlyPaymentDelivery(t, deliveries).err
	require.Error(t, unknownErr)
	require.False(t, messaging.IsNonRetryable(unknownErr))
	require.EqualValues(t, 22, broker.committedOffset(t))
	var unknownStatus string
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, unknownID).Scan(&unknownStatus))
	require.Equal(t, "received", unknownStatus)
	stop()
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	var status model.InstallmentStatus
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, installment).Scan(&status))
	require.Equal(t, model.PaidInstallmentStatus, status)
}
