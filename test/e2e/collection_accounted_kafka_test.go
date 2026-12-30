//go:build development && e2e

package e2e_test

import (
	"encoding/json"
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
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&claims))
	require.Zero(t, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	var status model.InstallmentStatus
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, installment).Scan(&status))
	require.Equal(t, model.PaidInstallmentStatus, status)
}
