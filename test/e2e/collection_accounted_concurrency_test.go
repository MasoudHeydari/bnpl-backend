//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// The test-only transport controls when independent real consumers receive a
// verified FC result, without replacing the application or database code.
type collectionAccountingObservationBarrier struct {
	extcollection.Client
	blocked     atomic.Bool
	unavailable atomic.Bool
	ready       chan struct{}
	proceed     chan struct{}
}

func (f *collectionAccountingObservationBarrier) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	if f.unavailable.Load() {
		return extcollection.Result{}, cerr.ServiceUnavailable(fmt.Errorf("test: FC read unavailable"))
	}

	result, err := f.Client.GetByID(ctx, id)
	if err == nil && f.blocked.Load() {
		select {
		case f.ready <- struct{}{}:
		case <-ctx.Done():
			return extcollection.Result{}, ctx.Err()
		}
		select {
		case <-f.proceed:
		case <-ctx.Done():
			return extcollection.Result{}, ctx.Err()
		}
	}

	return result, err
}

func TestE2E_CollectionAccountedConcurrentDeliveryAndPolling(t *testing.T) {
	fx := activateCollectionPurchase(t)
	transport := &collectionAccountingObservationBarrier{Client: fx.app.External.CollectionPaymentClient, ready: make(chan struct{}, 3), proceed: make(chan struct{})}
	fx.app.External.CollectionPaymentClient = transport
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)
	broker := startEarlyPaymentBroker(t)
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = broker.inputTopic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = broker.inputTopic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()

	rows, err := fx.db.Query(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 2`, fx.contractID)
	require.NoError(t, err)
	var ids []model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	for rows.Next() {
		var id model.InstallmentID
		var amount uint64
		require.NoError(t, rows.Scan(&id, &amount, &account, &before))
		ids = append(ids, id)
		principal += amount
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Len(t, ids, 2, "exercise a genuine multi-installment Collection")
	var outboxBefore int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_outbox`).Scan(&outboxBefore))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	body, err := json.Marshal(map[string]any{"installment_ids": ids})
	require.NoError(t, err)
	res := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: auth, body: string(body), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches/" + created.Data.ID.String() + "/start", headers: auth, status: http.StatusAccepted})
	remote, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
	payload, err := json.Marshal(map[string]any{"snapshot_id": remote.CollectionPaymentID, "snapshot_revision": remote.SnapshotRevision, "payment_intent_id": remote.PaymentIntentID, "payment_attempt_id": remote.PaymentAttemptID, "journal_entry_id": uuid.NewString(), "amount_minor": principal, "currency": "IRR"})
	require.NoError(t, err)
	msg := messaging.Message{Topic: broker.inputTopic, Value: payload, Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}}

	assertEconomicState := func(t *testing.T, posted bool) {
		t.Helper()
		var settlements, allocations, liveClaims, paid, effects int
		var exposure, remaining uint64
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations a JOIN bnpl.repayment_batch_settlements s ON s.id=a.settlement_id WHERE s.batch_id=$1`, created.Data.ID).Scan(&allocations))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&liveClaims))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.installments WHERE id IN ($1,$2) AND status='paid'`, ids[0], ids[1]).Scan(&paid))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id IN ($2,$3)`, account, ids[0], ids[1]).Scan(&effects))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT remaining_principal_amount_minor FROM bnpl.contracts WHERE id=$1`, fx.contractID).Scan(&remaining))
		if posted {
			require.Equal(t, 1, settlements)
			require.Equal(t, 2, allocations)
			require.Zero(t, liveClaims)
			require.Equal(t, 2, paid)
			require.Equal(t, 2, effects)
			require.Equal(t, before-principal, exposure)
			require.Equal(t, before-principal, remaining)
		} else {
			require.Zero(t, settlements)
			require.Zero(t, allocations)
			require.Equal(t, 2, liveClaims)
			require.Zero(t, paid)
			require.Zero(t, effects)
			require.Equal(t, before, exposure)
			require.Equal(t, before, remaining)
		}
	}

	// A new event identity bypasses no authority. Wrong economics is rejected
	// by comparing with the real accepted snapshot, not by the Inbox replay.
	wrong := messaging.Message{Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}}
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(payload, &fields))
	fields["amount_minor"], err = json.Marshal(principal + 1)
	require.NoError(t, err)
	wrong.Value, err = json.Marshal(fields)
	require.NoError(t, err)
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, wrong))
	require.True(t, messaging.IsNonRetryable(awaitEarlyPaymentDelivery(t, deliveries).err))
	assertEconomicState(t, false)

	transport.unavailable.Store(true)
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	first := awaitEarlyPaymentDelivery(t, deliveries)
	require.Error(t, first.err)
	require.False(t, messaging.IsNonRetryable(first.err))
	assertEconomicState(t, false)

	// A real PostgreSQL write fault rolls back the posting transition and
	// every economic effect. The existing constraints remain enabled.
	_, err = fx.db.Exec(fx.ctx, `CREATE FUNCTION bnpl.test_collection_posting_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'TEST_COLLECTION_POSTING_FAULT' USING ERRCODE='40001'; END; $$; CREATE CONSTRAINT TRIGGER test_collection_posting_fault AFTER INSERT ON bnpl.repayment_batch_settlements DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION bnpl.test_collection_posting_fault()`)
	require.NoError(t, err)
	removed := false
	remove := func() {
		if !removed {
			removed = true
			_, dropErr := fx.db.Exec(context.Background(), `DROP TRIGGER test_collection_posting_fault ON bnpl.repayment_batch_settlements; DROP FUNCTION bnpl.test_collection_posting_fault()`)
			require.NoError(t, dropErr)
		}
	}
	t.Cleanup(remove)
	transport.unavailable.Store(false)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.Error(t, err)
	assertEconomicState(t, false)

	// Two deliveries of the same event and an independent polling worker
	// observe FC at the deterministic barrier before any may apply.
	transport.blocked.Store(true)
	remove()
	raceCtx, cancel := context.WithTimeout(fx.ctx, 20*time.Second)
	defer cancel()
	directDone, pollDone := make(chan error, 1), make(chan error, 1)
	go func() { directDone <- registry.Handle(raceCtx, msg) }()
	go func() { _, e := fx.app.UseCases.RepaymentBatch.Reconcile(raceCtx, created.Data.ID); pollDone <- e }()
	for i := 0; i < 3; i++ {
		select {
		case <-transport.ready:
		case directErr := <-directDone:
			t.Fatalf("direct delivery exited before observation barrier: %v", directErr)
		case pollErr := <-pollDone:
			t.Fatalf("polling exited before observation barrier: %v", pollErr)
		case <-raceCtx.Done():
			t.Fatal("three independent observations did not reach the barrier")
		}
	}
	transport.blocked.Store(false)
	close(transport.proceed)
	require.NoError(t, <-directDone)
	require.NoError(t, <-pollDone)
	for i := 0; i < 20; i++ {
		if delivery := awaitEarlyPaymentDelivery(t, deliveries); delivery.err == nil {
			break
		} else if i == 19 {
			t.Fatalf("broker delivery did not reconcile: %v", delivery.err)
		}
	}
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 2 }, 10*time.Second, 100*time.Millisecond)
	assertEconomicState(t, true)
	var afterOutbox int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_outbox`).Scan(&afterOutbox))
	require.GreaterOrEqual(t, afterOutbox, outboxBefore)
	// Late redelivery with a distinct event identity must not duplicate the
	// credit facts, settlements, claim release, or outbox effects.
	msg.Headers["x-event-id"] = []byte(uuid.NewString())
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, msg))
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	assertEconomicState(t, true)
	var replayOutbox int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_outbox`).Scan(&replayOutbox))
	require.Equal(t, afterOutbox, replayOutbox)
}
