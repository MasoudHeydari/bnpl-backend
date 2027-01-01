//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// Fault injection: FC's contract preserves original posting and reversal
// identity. A contradictory response must not block unrelated Kafka records.
func TestE2E_CollectionDurableConflictDoesNotBlockPartition(t *testing.T) {
	fx := activateCollectionPurchase(t)
	ctx := trace.WithCorrelationID(fx.ctx, uuid.NewString())
	type installmentFact struct {
		id        model.InstallmentID
		principal uint64
	}
	rows, err := fx.db.Query(ctx, `SELECT id,principal_amount_minor FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 3`, fx.contractID)
	require.NoError(t, err)
	var installments []installmentFact
	for rows.Next() {
		var item installmentFact
		require.NoError(t, rows.Scan(&item.id, &item.principal))
		installments = append(installments, item)
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Len(t, installments, 3, "fixture must provide three independent installment claims")
	var before uint64
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT a.exposure_amount_minor FROM bnpl.credit_accounts a JOIN bnpl.contracts c ON c.credit_account_id=a.id WHERE c.id=$1`, fx.contractID).Scan(&before))
	type prepared struct {
		id       uuid.UUID
		response *pb.CollectionPaymentStatusResponse
		message  messaging.Message
	}
	var batches []prepared
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	const base = "/api/v1/repayment-batches"
	for i, item := range installments {
		auth[header.IdempotencyKey] = uuid.NewString()
		created := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
			method: http.MethodPost, path: base, headers: auth,
			body: fmt.Sprintf(`{"installment_ids":[%q]}`, item.id.String()), status: http.StatusAccepted,
		})
		var decoded struct {
			Data struct {
				ID uuid.UUID `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(created.Body.Bytes(), &decoded))
		auth[header.IdempotencyKey] = uuid.NewString()
		callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
			method: http.MethodPost, path: base + "/" + decoded.Data.ID.String() + "/start", headers: auth, status: http.StatusAccepted,
		})
		var raw []byte
		var collectionID, key string
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT snapshot,financial_collection_payment_id,idempotency_key FROM bnpl.repayment_batches WHERE id=$1`, decoded.Data.ID).Scan(&raw, &collectionID, &key))
		var plan collectionpayment.Plan
		require.NoError(t, json.Unmarshal(raw, &plan))
		require.NoError(t, fx.fc.SetCollectionOutcome(collectionID, extcollection.Succeeded))
		remote, err := fx.fc.GetBySource(ctx, decoded.Data.ID)
		require.NoError(t, err)
		require.True(t, remote.IsAuthoritativelySettled())
		// The same customer can have only one live collection claim. A and B
		// are independently posted through the normal path; C remains unposted
		// until its healthy Kafka notification is applied.
		if i < 2 {
			_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, decoded.Data.ID)
			require.NoError(t, err)
		}

		response := canonicalReversalResponse(t, plan, remote, key, uuid.NewString())
		if i != 0 {
			response.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED
			response.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED
			response.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED
			response.BankReversals = nil
			response.AggregateRevision = remote.AggregateRevision
		}

		payload, err := json.Marshal(map[string]any{
			"snapshot_id": collectionID, "snapshot_revision": remote.SnapshotRevision,
			"payment_intent_id": remote.PaymentIntentID, "payment_attempt_id": remote.PaymentAttemptID,
			"journal_entry_id": uuid.NewString(), "amount_minor": plan.TotalMinor, "currency": string(plan.Currency),
		})
		require.NoError(t, err)
		batches = append(batches, prepared{id: decoded.Data.ID, response: response, message: messaging.Message{
			Value: payload, Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)},
		}})
	}

	server := connectReversalObservationServer(t, fx, batches[0].response, batches[1].response, batches[2].response)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batches[0].id)
	require.NoError(t, err, "record the original valid reversal evidence")
	conflict := proto.Clone(batches[0].response).(*pb.CollectionPaymentStatusResponse)
	conflict.BankReversals[0].Amount.AmountMinor++
	server.response.Store(conflict)
	broker := startEarlyPaymentBroker(t)
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = broker.inputTopic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = broker.inputTopic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()
	for _, batch := range batches {
		require.NoError(t, broker.producer.Publish(ctx, broker.inputTopic, batch.message))
	}
	first := awaitEarlyPaymentDelivery(t, deliveries)
	require.EqualValues(t, 0, first.message.Offset)
	require.Error(t, first.err)
	var reason, inbox string
	var observations int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, batches[0].id).Scan(&reason))
	require.Equal(t, "collection_reversal_evidence_conflict", reason)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batches[0].id).Scan(&observations))
	require.Equal(t, 3, observations)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, string(batches[0].message.Headers["x-event-id"])).Scan(&inbox))
	t.Logf("first offset=%d terminal=%v inbox=%s durable observations=%d", first.message.Offset, messaging.IsNonRetryable(first.err), inbox, observations)
	if !messaging.IsNonRetryable(first.err) {
		for i := 0; i < 2; i++ {
			retry := awaitEarlyPaymentDelivery(t, deliveries)
			require.EqualValues(t, 0, retry.message.Offset)
			require.Error(t, retry.err)
		}
		stop()
		deliveries, stop = broker.subscribe(t, registry.Handle)
		defer stop()
		restarted := awaitEarlyPaymentDelivery(t, deliveries)
		require.EqualValues(t, 0, restarted.message.Offset)
		var healthyInbox, healthySettlements int
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.integration_inbox WHERE event_id IN ($1,$2)`, string(batches[1].message.Headers["x-event-id"]), string(batches[2].message.Headers["x-event-id"])).Scan(&healthyInbox))
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id IN ($1,$2)`, batches[1].id, batches[2].id).Scan(&healthySettlements))
		require.Equal(t, 1, healthySettlements)
		require.Zero(t, healthyInbox)
		t.Logf("baseline restart offset=%d committed=%d healthy inbox=%d settlements=%d", restarted.message.Offset, broker.committedOffset(t), healthyInbox, healthySettlements)
		broker.assertNoQuarantine(t)
		t.Fatal("durable conflict remained retryable, blocking healthy records")
	}

	require.Equal(t, "failed", inbox)
	for i := 1; i < 3; i++ {
		delivery := awaitEarlyPaymentDelivery(t, deliveries)
		require.EqualValues(t, i, delivery.message.Offset)
		require.NoError(t, delivery.err)
	}
	require.Eventually(t, func() bool { return broker.committedOffset(t) == 3 }, 10*time.Second, 100*time.Millisecond)
	client, err := sarama.NewClient([]string{broker.addr}, sarama.NewConfig())
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Close()) }()
	end, err := client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 1, end)
	stop()
	deliveries, stop = broker.subscribe(t, registry.Handle)
	defer stop()
	require.NoError(t, broker.producer.Publish(ctx, broker.inputTopic, batches[0].message))
	replay := awaitEarlyPaymentDelivery(t, deliveries)
	require.EqualValues(t, 3, replay.message.Offset)
	require.True(t, messaging.IsNonRetryable(replay.err))
	require.Eventually(t, func() bool { return broker.committedOffset(t) == 4 }, 10*time.Second, 100*time.Millisecond)
	var exposure uint64
	var settlements, effects int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT a.exposure_amount_minor FROM bnpl.credit_accounts a JOIN bnpl.contracts c ON c.credit_account_id=a.id WHERE c.id=$1`, fx.contractID).Scan(&exposure))
	require.Equal(t, before-installments[0].principal-installments[1].principal-installments[2].principal, exposure)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id IN ($1,$2,$3)`, batches[0].id, batches[1].id, batches[2].id).Scan(&settlements))
	require.Equal(t, 3, settlements)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE type='exposure_decreased' AND reference_id IN ($1,$2,$3)`, installments[0].id, installments[1].id, installments[2].id).Scan(&effects))
	require.Equal(t, 3, effects)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batches[0].id).Scan(&observations))
	require.Equal(t, 3, observations)

	// A new historical posting contradiction is also permanent, but no
	// failure before durable evidence and Inbox finalization may advance
	// the partition. This injects real database errors in the isolated DB.
	stop()
	badHistorical := proto.Clone(batches[0].response).(*pb.CollectionPaymentStatusResponse)
	badHistorical.AggregateRevision++
	badHistorical.BankReversals = nil
	badHistorical.PostedAllocations[0].PostingReference = "contradictory-original-posting"
	server.response.Store(badHistorical)
	next := batches[0].message
	next.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	require.NoError(t, broker.producer.Publish(ctx, broker.inputTopic, next))
	for _, fault := range []struct {
		name string
		ddl  string
		drop string
	}{
		{"evidence insert", "CREATE TRIGGER test_collection_conflict_fault BEFORE INSERT ON bnpl.repayment_batch_reversal_observations FOR EACH ROW EXECUTE FUNCTION bnpl.test_collection_conflict_fault()", "DROP TRIGGER test_collection_conflict_fault ON bnpl.repayment_batch_reversal_observations"},
		{"commit rejection", "CREATE CONSTRAINT TRIGGER test_collection_conflict_fault AFTER INSERT ON bnpl.repayment_batch_reversal_observations DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION bnpl.test_collection_conflict_fault()", "DROP TRIGGER test_collection_conflict_fault ON bnpl.repayment_batch_reversal_observations"},
		{"Inbox finalization", "CREATE TRIGGER test_collection_conflict_fault BEFORE UPDATE ON bnpl.integration_inbox FOR EACH ROW WHEN (NEW.failure_code = 'collection_financial_evidence_conflict') EXECUTE FUNCTION bnpl.test_collection_conflict_fault()", "DROP TRIGGER test_collection_conflict_fault ON bnpl.integration_inbox"},
	} {
		t.Run(fault.name, func(t *testing.T) {
			_, err := fx.db.Exec(ctx, "CREATE FUNCTION bnpl.test_collection_conflict_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'TEST_COLLECTION_CONFLICT_FAULT' USING ERRCODE='40001'; END; $$; "+fault.ddl)
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := fx.db.Exec(context.Background(), fault.drop+"; DROP FUNCTION bnpl.test_collection_conflict_fault()")
				require.NoError(t, err)
			})
			deliveries, stop := broker.subscribe(t, registry.Handle)
			defer stop()
			failed := awaitEarlyPaymentDelivery(t, deliveries)
			require.EqualValues(t, 4, failed.message.Offset)
			require.Error(t, failed.err)
			require.False(t, messaging.IsNonRetryable(failed.err))
			require.EqualValues(t, 4, broker.committedOffset(t))
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1`, string(next.Headers["x-event-id"])).Scan(&inbox))
			require.Equal(t, "received", inbox)
			require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batches[0].id).Scan(&observations))
			require.Equal(t, 3, observations)
		})
	}

	// Failure before a quarantine write must leave the source offset unmarked.
	// Simulate loss of the acknowledgement after an actual successful broker
	// publish too: a duplicate is identifiable by the same quarantine key.
	var release atomic.Bool
	var lostAck atomic.Bool
	publishAttempt := make(chan struct{}, 1)
	faultPublisher := fakeProviderPaymentPublisher(func(ctx context.Context, topic string, msg messaging.Message) error {
		if !release.Load() {
			select {
			case publishAttempt <- struct{}{}:
			default:
			}
			return errors.New("isolated quarantine unavailable")
		}

		if err := broker.producer.Publish(ctx, topic, msg); err != nil {
			return err
		}

		if lostAck.CompareAndSwap(false, true) {
			return errors.New("isolated quarantine acknowledgement lost")
		}

		return nil
	})
	deliveries, stop = broker.subscribe(t, registry.Handle, faultPublisher)
	defer stop()
	terminal := awaitEarlyPaymentDelivery(t, deliveries)
	require.EqualValues(t, 4, terminal.message.Offset)
	require.True(t, messaging.IsNonRetryable(terminal.err))
	select {
	case <-publishAttempt:
	case <-time.After(10 * time.Second):
		t.Fatal("quarantine publication was not attempted")
	}
	require.EqualValues(t, 4, broker.committedOffset(t))
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1`, string(next.Headers["x-event-id"])).Scan(&inbox))
	require.Equal(t, "failed", inbox)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batches[0].id).Scan(&observations))
	require.Equal(t, 4, observations)
	end, err = client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 2, end)

	// A later healthy FC response cannot turn the previously committed
	// terminal event into success. Recovery uses the exact Inbox disposition.
	clean := proto.Clone(batches[0].response).(*pb.CollectionPaymentStatusResponse)
	clean.AggregateRevision = badHistorical.AggregateRevision + 1
	clean.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED
	clean.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED
	clean.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED
	clean.BankReversals = nil
	server.response.Store(clean)
	gets := server.getCalls.Load()
	release.Store(true)
	require.Eventually(t, func() bool { return broker.committedOffset(t) == 5 }, 20*time.Second, 100*time.Millisecond)
	require.Equal(t, gets, server.getCalls.Load())
	require.True(t, lostAck.Load())
	end, err = client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 4, end)
	reader, err := sarama.NewConsumerFromClient(client)
	require.NoError(t, err)
	defer func() { require.NoError(t, reader.Close()) }()
	partition, err := reader.ConsumePartition(broker.quarantineTopic, 0, 2)
	require.NoError(t, err)
	defer func() { require.NoError(t, partition.Close()) }()
	keys := make([]string, 0, 2)
	for len(keys) < 2 {
		select {
		case msg := <-partition.Messages():
			require.NotNil(t, msg)
			keys = append(keys, string(msg.Key))
		case <-time.After(10 * time.Second):
			t.Fatal("missing quarantine duplicate")
		}
	}
	require.NotEmpty(t, keys[0])
	require.Equal(t, keys[0], keys[1])

	// The broker's delivery reads a healthy observation but pauses before
	// applying it. A concurrent real registry delivery of the same exact
	// event commits contradictory evidence first. The broker must honor
	// the committed failed Inbox rather than mark its offset as success.
	// The preceding offset has committed. Discard its test-observation
	// notifications so the bounded helper buffer cannot drop the new delivery.
	for len(deliveries) != 0 {
		<-deliveries
	}
	concurrent := batches[0].message
	concurrent.Topic = broker.inputTopic
	concurrent.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	server.blocked.Store(true)
	require.NoError(t, broker.producer.Publish(ctx, broker.inputTopic, concurrent))
	select {
	case <-server.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("broker delivery did not enter real gRPC observation barrier")
	}
	lateContradiction := proto.Clone(badHistorical).(*pb.CollectionPaymentStatusResponse)
	lateContradiction.AggregateRevision = clean.AggregateRevision
	server.response.Store(lateContradiction)
	server.blocked.Store(false)
	otherDelivery := registry.Handle(ctx, concurrent)
	require.True(t, messaging.IsNonRetryable(otherDelivery), "second delivery commits the terminal Inbox outcome")
	close(server.proceed)
	firstDelivery := awaitEarlyPaymentDelivery(t, deliveries)
	// The subscriber's observation buffer may still contain earlier retries
	// of offset 4. Consume only until the exact new record is observed.
	for firstDelivery.message.Offset < 5 {
		firstDelivery = awaitEarlyPaymentDelivery(t, deliveries)
	}
	require.EqualValues(t, 5, firstDelivery.message.Offset)
	require.True(t, messaging.IsNonRetryable(firstDelivery.err))
	require.Eventually(t, func() bool { return broker.committedOffset(t) == 6 }, 20*time.Second, 100*time.Millisecond)
	end, err = client.GetOffset(broker.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.EqualValues(t, 5, end)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1`, string(concurrent.Headers["x-event-id"])).Scan(&inbox))
	require.Equal(t, "failed", inbox)

	// An old but otherwise consistent FC aggregate is a freshness race,
	// not permission to quarantine based on an older batch incident.
	stale := batches[0].message
	stale.Topic = broker.inputTopic
	stale.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	staleResponse := proto.Clone(batches[0].response).(*pb.CollectionPaymentStatusResponse)
	staleResponse.BankReversals = nil // no previously conflicting reversal identity
	server.response.Store(staleResponse)
	staleErr := registry.Handle(ctx, stale)
	require.Error(t, staleErr)
	require.False(t, messaging.IsNonRetryable(staleErr))
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1`, string(stale.Headers["x-event-id"])).Scan(&inbox))
	require.Equal(t, "received", inbox)

	require.NoError(t, fx.db.QueryRow(ctx, `SELECT a.exposure_amount_minor FROM bnpl.credit_accounts a JOIN bnpl.contracts c ON c.credit_account_id=a.id WHERE c.id=$1`, fx.contractID).Scan(&exposure))
	require.Equal(t, before-installments[0].principal-installments[1].principal-installments[2].principal, exposure)
	require.Zero(t, server.unexpectedCommands.Load())

	// Rebalance a real consumer group across two partitions. While quarantine
	// publication for the failed record is unavailable, a fresh healthy
	// notification on the other partition must commit independently.
	stop()
	require.NoError(t, broker.admin.CreatePartitions(broker.inputTopic, 2, nil, false))
	release.Store(false)
	_, firstStop := broker.subscribe(t, registry.Handle, faultPublisher)
	defer firstStop()
	_, secondStop := broker.subscribe(t, registry.Handle, faultPublisher)
	defer secondStop()
	require.Eventually(t, func() bool {
		groups, err := broker.admin.DescribeConsumerGroups([]string{broker.groupID})
		return err == nil && len(groups) == 1 && groups[0].State == "Stable" && len(groups[0].Members) == 2
	}, 30*time.Second, 100*time.Millisecond)

	producerConfig := sarama.NewConfig()
	producerConfig.Producer.Return.Successes = true
	producerConfig.Producer.RequiredAcks = sarama.WaitForAll
	producerConfig.Producer.Partitioner = sarama.NewManualPartitioner
	manual, err := sarama.NewSyncProducer([]string{broker.addr}, producerConfig)
	require.NoError(t, err)
	defer func() { require.NoError(t, manual.Close()) }()
	publishPartition := func(partition int32, msg messaging.Message) int64 {
		record := &sarama.ProducerMessage{Topic: broker.inputTopic, Partition: partition, Value: sarama.ByteEncoder(msg.Value)}
		for k, v := range msg.Headers {
			record.Headers = append(record.Headers, sarama.RecordHeader{Key: []byte(k), Value: v})
		}
		got, offset, err := manual.SendMessage(record)
		require.NoError(t, err)
		require.Equal(t, partition, got)
		return offset
	}
	blockedOffset := publishPartition(0, concurrent)
	require.EqualValues(t, 6, blockedOffset)
	healthy := batches[1].message
	healthy.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	require.EqualValues(t, 0, publishPartition(1, healthy))
	offsets := func() (int64, int64, bool) {
		result, err := broker.admin.ListConsumerGroupOffsets(broker.groupID, map[string][]int32{broker.inputTopic: {0, 1}})
		if err != nil {
			return 0, 0, false
		}
		p0, p1 := result.GetBlock(broker.inputTopic, 0), result.GetBlock(broker.inputTopic, 1)
		if p0 == nil || p1 == nil || p0.Err != sarama.ErrNoError || p1.Err != sarama.ErrNoError {
			return 0, 0, false
		}
		return p0.Offset, p1.Offset, true
	}
	require.Eventually(t, func() bool { p0, p1, ok := offsets(); return ok && p0 == blockedOffset && p1 == 1 }, 30*time.Second, 100*time.Millisecond)
	require.NoError(t, fx.db.QueryRow(ctx, "SELECT status FROM bnpl.integration_inbox WHERE event_id=$1", string(healthy.Headers["x-event-id"])).Scan(&inbox))
	require.Equal(t, "processed", inbox)
	// Removing one group member causes another rebalance while the blocked
	// offset remains uncommitted. Retry of that exact source record is safe.
	secondStop()
	release.Store(true)
	require.Eventually(t, func() bool { p0, p1, ok := offsets(); return ok && p0 == blockedOffset+1 && p1 == 1 }, 30*time.Second, 100*time.Millisecond)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT a.exposure_amount_minor FROM bnpl.credit_accounts a JOIN bnpl.contracts c ON c.credit_account_id=a.id WHERE c.id=$1`, fx.contractID).Scan(&exposure))
	require.Equal(t, before-installments[0].principal-installments[1].principal-installments[2].principal, exposure)
	require.Zero(t, server.unexpectedCommands.Load())
}
