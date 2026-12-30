//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_CollectionAccountedCommitAckLossAndPollingFirst(t *testing.T) {
	fx := activateCollectionPurchase(t)
	fault := &checkoutCommitFaultPool{Pool: fx.app.Pool}
	fx.app.Pool = fault
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)
	broker := startEarlyPaymentBroker(t)
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = broker.inputTopic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = broker.inputTopic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)

	var account model.CreditAccountID
	var before uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT a.id,a.exposure_amount_minor FROM bnpl.contracts c JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1`, fx.contractID).Scan(&account, &before))
	type purchase struct {
		id          uuid.UUID
		installment model.InstallmentID
		principal   uint64
		msg         messaging.Message
	}
	newPostedCollection := func() purchase {
		t.Helper()
		var p purchase
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id,principal_amount_minor FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&p.installment, &p.principal))
		auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
		auth[header.IdempotencyKey] = uuid.NewString()
		response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, p.installment.String()), status: http.StatusAccepted})
		var created struct {
			Data struct {
				ID uuid.UUID `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
		p.id = created.Data.ID
		require.NotEqual(t, uuid.Nil, p.id)
		auth[header.IdempotencyKey] = uuid.NewString()
		callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches/" + p.id.String() + "/start", headers: auth, status: http.StatusAccepted})
		remote, err := fx.fc.GetBySource(fx.ctx, p.id)
		require.NoError(t, err)
		require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
		payload, err := json.Marshal(map[string]any{"snapshot_id": remote.CollectionPaymentID, "snapshot_revision": remote.SnapshotRevision, "payment_intent_id": remote.PaymentIntentID, "payment_attempt_id": remote.PaymentAttemptID, "journal_entry_id": uuid.NewString(), "amount_minor": p.principal, "currency": "IRR"})
		require.NoError(t, err)
		p.msg = messaging.Message{Topic: broker.inputTopic, Value: payload, Headers: map[string][]byte{"x-event-type": []byte(collectionaccounted.EventType), "x-event-id": []byte(uuid.NewString())}}
		return p
	}
	assertPosted := func(p purchase, expectedExposure uint64) {
		t.Helper()
		var settlement, allocation, effects, claims int
		var exposure uint64
		var installmentStatus model.InstallmentStatus
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, p.id).Scan(&settlement))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations a JOIN bnpl.repayment_batch_settlements s ON s.id=a.settlement_id WHERE s.batch_id=$1 AND a.installment_id=$2`, p.id, p.installment).Scan(&allocation))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id=$2`, account, p.installment).Scan(&effects))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, p.id).Scan(&claims))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, p.installment).Scan(&installmentStatus))
		require.Equal(t, 1, settlement)
		require.Equal(t, 1, allocation)
		require.Equal(t, 1, effects)
		require.Zero(t, claims)
		require.Equal(t, expectedExposure, exposure)
		require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
	}

	first := newPostedCollection()
	observer := independentCommitObserver(t, fx.db)
	fault.observe = func() bool {
		var n int
		err := observer.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, first.id).Scan(&n)
		return err == nil && n == 1
	}
	lost := make(chan error, 1)
	_, stop := broker.subscribe(t, func(ctx context.Context, msg messaging.Message) error {
		err := registry.Handle(ctx, msg)
		if errors.Is(err, errCheckoutCommitLost) {
			// Hold the delivery before the consumer can mark the offset. The
			// test restarts this actual group after independently proving COMMIT.
			lost <- err
			<-ctx.Done()
		}
		return err
	})
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, first.msg))
	select {
	case lostErr := <-lost:
		require.ErrorIs(t, lostErr, errCheckoutCommitLost)
	case <-time.After(30 * time.Second):
		t.Fatal("expected commit acknowledgement loss not observed")
	}
	assertPosted(first, before-first.principal)
	var inboxStatus string
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1 AND source_service='financial-core'`, string(first.msg.Headers["x-event-id"])).Scan(&inboxStatus))
	require.Equal(t, "received", inboxStatus, "the economic commit happened before the transport acknowledgement")
	require.LessOrEqual(t, broker.committedOffset(t), int64(0))
	stop()
	require.Equal(t, 1, fault.lost)
	// Reconstruct the production use cases and consumer registry from the same
	// persistent database, no in-process financial success cache.
	fx.app.Pool = fault.Pool
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)
	registry, err = fx.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 1 }, 10*time.Second, 100*time.Millisecond)
	assertPosted(first, before-first.principal)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.integration_inbox WHERE event_id=$1 AND source_service='financial-core'`, string(first.msg.Headers["x-event-id"])).Scan(&inboxStatus))
	require.Equal(t, "processed", inboxStatus)

	// Payment on another installment completes via polling while Kafka is
	// stopped. Resuming Kafka delivers the late event without repeating Apply.
	stop()
	second := newPostedCollection()
	require.NotEqual(t, first.installment, second.installment)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, second.id)
	require.NoError(t, err)
	after := before - first.principal - second.principal
	assertPosted(first, after)
	assertPosted(second, after)
	var outboxBefore int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_outbox`).Scan(&outboxBefore))
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, second.msg))
	deliveries, stop = broker.subscribe(t, registry.Handle)
	defer stop()
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) >= 2 }, 10*time.Second, 100*time.Millisecond)
	assertPosted(first, after)
	assertPosted(second, after)
	var outboxAfter int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.integration_outbox`).Scan(&outboxAfter))
	require.Equal(t, outboxBefore, outboxAfter)
	broker.assertNoQuarantine(t)
}
