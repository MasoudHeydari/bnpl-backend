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

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantrefund"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// The test hook executes after the production local claim commits and before
// the simulated FC accepts Prepare. The authoritative merchant refund handler
// and worker, rather than a synthetic buyer-credit mutation, perform the work.
type collectionRefundPrepareHook struct {
	extcollection.Client
	before func(collectionpayment.Plan)
}

func (f *collectionRefundPrepareHook) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	if f.before != nil {
		f.before(plan)
		f.before = nil
	}
	return f.Client.Prepare(ctx, plan, key)
}

// Merchant refund notifications govern merchant settlement economics only.
// They are not authority to erase the buyer's FC-recognized Collection debt.
// This tests the real existing refund intake/application against each stage
// of the buyer Collection, without inventing refund or compensation RPCs.
func TestE2E_CollectionAndAuthoritativeMerchantRefund(t *testing.T) {
	for _, full := range []bool{false, true} {
		name := "partial-through-lifecycle"
		if full {
			name = "full-merchant-refund-before-claim"
		}
		t.Run(name, func(t *testing.T) { exerciseCollectionMerchantRefund(t, full) })
	}
}

func exerciseCollectionMerchantRefund(t *testing.T, full bool) {
	fx := activateCollectionPurchase(t)
	observation := &collectionAccountingObservationBarrier{Client: fx.app.External.CollectionPaymentClient, ready: make(chan struct{}, 1), proceed: make(chan struct{})}
	transport := &collectionRefundPrepareHook{Client: observation}
	fx.app.External.CollectionPaymentClient = transport
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)
	refundHandler, err := merchantrefund.New(fx.app.UseCases.MerchantSettlement)
	require.NoError(t, err)
	const topic = "isolated-collection-refund-accounted"
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = topic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = topic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	var installment model.InstallmentID
	var account model.CreditAccountID
	var merchant model.ExternalMerchantID
	var gross, principal, exposureBefore uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor,c.requested_amount_minor,m.external_merchant_id FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id JOIN bnpl.merchant_profiles m ON m.id=c.merchant_profile_id WHERE c.id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &exposureBefore, &gross, &merchant))
	var revision int64
	var batch uuid.UUID
	assertExposure := func(want uint64) {
		t.Helper()
		var exposure uint64
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.Equal(t, want, exposure)
	}
	refund := func(remaining uint64, expectedExposure uint64) {
		t.Helper()
		revision++
		id := uuid.NewString()
		payload, err := json.Marshal(map[string]any{"event_id": id, "event_type": "merchant_refund_result", "event_version": "1", "source_service": "financial-core", "correlation_id": id, "occurred_at": time.Now().UTC(), "data": map[string]any{"status": "succeeded", "source_type": "bnpl_contract", "source_id": fx.contractID.String(), "refund_id": id, "financial_refund_ref": id, "external_merchant_id": merchant.String(), "currency": "IRR", "remaining_gross_amount_minor": remaining, "revision": revision, "reason_code": "purchase_refund"}})
		require.NoError(t, err)
		message := messaging.Message{Value: payload}
		// Replay the exact event after application; no duplicate adjustment.
		for range 2 {
			require.NoError(t, refundHandler.Handle(fx.ctx, message))
			require.NoError(t, fx.app.UseCases.MerchantSettlement.ProcessAuthoritativeRefunds(fx.ctx))
		}
		var applied, adjustments int
		var actualGross uint64
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.merchant_settlement_refund_inbox WHERE contract_id=$1 AND applied_at IS NOT NULL`, fx.contractID).Scan(&applied))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.merchant_settlement_adjustments WHERE contract_id=$1`, fx.contractID).Scan(&adjustments))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT revised_gross_amount_minor FROM bnpl.merchant_settlement_adjustments WHERE contract_id=$1 AND command_key=$2`, fx.contractID, id).Scan(&actualGross))
		require.EqualValues(t, revision, applied)
		require.EqualValues(t, revision, adjustments)
		require.Equal(t, remaining, actualGross)
		assertExposure(expectedExposure)
	}
	step := gross / 10
	require.Positive(t, step)
	if full {
		refund(0, exposureBefore)
	} else {
		refund(gross-step, exposureBefore)
	}
	if !full {
		transport.before = func(plan collectionpayment.Plan) {
			var claims int
			require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claims))
			require.Equal(t, 1, claims, "real local claim committed before financial Prepare")
			refund(gross-2*step, exposureBefore)
		}
	}
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var decoded struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &decoded))
	batch = decoded.Data.ID
	require.NotEqual(t, uuid.Nil, batch)
	if !full {
		refund(gross-3*step, exposureBefore)
	}
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches/" + batch.String() + "/start", headers: auth, status: http.StatusAccepted})
	result, err := fx.fc.GetBySource(fx.ctx, batch)
	require.NoError(t, err)
	if !full {
		refund(gross-4*step, exposureBefore)
	}
	require.NoError(t, fx.fc.SetCollectionOutcome(result.CollectionPaymentID, extcollection.AccountingPending))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, batch)
	require.NoError(t, err)
	if !full {
		refund(gross-5*step, exposureBefore)
	}
	assertExposure(exposureBefore)
	var claims, settlements int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, batch).Scan(&claims))
	require.Equal(t, 1, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, batch).Scan(&settlements))
	require.Zero(t, settlements)
	require.NoError(t, fx.fc.SetCollectionOutcome(result.CollectionPaymentID, extcollection.Succeeded))
	data, err := json.Marshal(map[string]any{"snapshot_id": result.CollectionPaymentID, "snapshot_revision": result.SnapshotRevision, "payment_intent_id": result.PaymentIntentID, "payment_attempt_id": result.PaymentAttemptID, "journal_entry_id": uuid.NewString(), "amount_minor": principal, "currency": "IRR"})
	require.NoError(t, err)
	msg := messaging.Message{Topic: topic, Value: data, Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}}
	if !full {
		observation.blocked.Store(true)
		raceCtx, cancel := context.WithTimeout(fx.ctx, 15*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- registry.Handle(raceCtx, msg) }()
		select {
		case <-observation.ready:
		case <-raceCtx.Done():
			t.Fatal("accounted callback did not reach read barrier")
		}
		refund(gross-6*step, exposureBefore)
		observation.blocked.Store(false)
		close(observation.proceed)
		require.NoError(t, <-done)
	} else {
		require.NoError(t, registry.Handle(fx.ctx, msg))
	}
	if !full {
		refund(gross-7*step, exposureBefore-principal)
	}
	require.NoError(t, registry.Handle(fx.ctx, msg))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, batch)
	require.NoError(t, err)
	assertExposure(exposureBefore - principal)
	var allocation, effects int
	var status model.InstallmentStatus
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, batch).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations a JOIN bnpl.repayment_batch_settlements s ON s.id=a.settlement_id WHERE s.batch_id=$1 AND a.installment_id=$2`, batch, installment).Scan(&allocation))
	require.Equal(t, 1, allocation)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id=$2`, account, installment).Scan(&effects))
	require.Equal(t, 1, effects)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, batch).Scan(&claims))
	require.Zero(t, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, installment).Scan(&status))
	require.Equal(t, model.PaidInstallmentStatus, status)
}
