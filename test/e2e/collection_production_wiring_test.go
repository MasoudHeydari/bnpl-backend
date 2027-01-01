//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// The actual bootstrap, real HTTP handler and isolated PostgreSQL claim and
// posting paths are used; only the external FC and other external providers
// are the configured Development simulation. No test resolver is injected.
func TestE2E_CollectionPrincipalProductionWiring(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var status model.ContractStatus
	var entitlement model.ExternalMerchantEntitlementID
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status,financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1", fx.contractID).Scan(&status, &entitlement))
	require.Equal(t, model.ActiveContractStatus, status)
	require.False(t, entitlement.IsZero())

	var installment model.InstallmentID
	var principal uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id,principal_amount_minor FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal))
	require.Positive(t, principal)
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	body := fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String())
	const base = "/api/v1/repayment-batches"
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: body, status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID     uuid.UUID `json:"id"`
			Status string    `json:"status"`
			Total  uint64    `json:"total_amount_minor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	require.Equal(t, "prepared", created.Data.Status)
	require.Equal(t, principal, created.Data.Total)

	var snapshot []byte
	var remoteID, fingerprint string
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT snapshot,financial_collection_payment_id,snapshot_fingerprint FROM bnpl.repayment_batches WHERE id=$1`, created.Data.ID).Scan(&snapshot, &remoteID, &fingerprint))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(snapshot, &plan))
	require.NoError(t, plan.Validate())
	require.Len(t, plan.Items, 1)
	require.Equal(t, installment, plan.Items[0].InstallmentID)
	require.Empty(t, plan.Items[0].FundingShares)
	require.Len(t, plan.Items[0].Components, 1)
	component := plan.Items[0].Components[0]
	require.Equal(t, entitlement.String(), component.FinancialClaimID)
	require.Len(t, component.Allocations, 1)
	require.Equal(t, entitlement.String(), component.Allocations[0].RecognitionReference)
	require.Equal(t, "platform", component.Allocations[0].BeneficiaryType)
	require.NotEmpty(t, fingerprint)

	replayed := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: body, status: http.StatusAccepted})
	require.Contains(t, replayed.Body.String(), created.Data.ID.String())
	var claims int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE installment_id=$1 AND released_at IS NULL`, installment).Scan(&claims))
	require.Equal(t, 1, claims)

	path := base + "/" + created.Data.ID.String()
	auth[header.IdempotencyKey] = uuid.NewString()
	started := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: auth, status: http.StatusAccepted})
	require.Contains(t, started.Body.String(), "redirect_url")
	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.AccountingPending))
	_, err := fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	var installmentStatus model.InstallmentStatus
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&installmentStatus))
	require.NotEqual(t, model.PaidInstallmentStatus, installmentStatus)

	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.Succeeded))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&installmentStatus))
	require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
}

func activateCollectionPurchase(t *testing.T) fakeProviderCheckoutFixture {
	t.Helper()
	return activateCollectionPurchaseWithProvider(t, "sandbox_payment")
}

func activateCollectionPurchaseWithProvider(t *testing.T, provider string) fakeProviderCheckoutFixture {
	t.Helper()
	fx := confirmOnboardedFakeProviderCheckout(t, func(cfg *config.Config) {
		// Collection Start requires an explicit provider and trusted return URL.
		// This fixture selects the existing Development sandbox, not a live bank.
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = provider
	})
	require.NoError(t, fx.fc.SetCheckoutOutcome(fx.paymentIntentID, extcheckout.SucceededPaymentStatus))
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	topic := fx.app.Config.PaymentResultsTopic()
	publisher := fakeProviderPaymentPublisher(func(ctx context.Context, destination string, msg messaging.Message) error {
		require.Equal(t, topic, destination)
		return registry.Handle(ctx, msg)
	})
	require.NoError(t, fx.fc.PublishPaymentResult(fx.ctx, publisher, topic, fx.paymentIntentID))

	return fx
}

// Single-item browser API must create the same collection root/claim as Batch,
// never a legacy CheckoutPayment repayment attempt.
func TestE2E_SingleInstallmentUsesCollection(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	var principal uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id,principal_amount_minor FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code, permission.InstallmentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	path := fmt.Sprintf("/api/v1/contracts/%s/installments/%s/pay", fx.contractID.String(), installment.String())
	body := `{"payment_channel":"gateway"}`
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path, headers: auth, body: body, status: http.StatusAccepted})
	var decoded struct {
		Data struct {
			CollectionID  uuid.UUID           `json:"collection_id"`
			InstallmentID model.InstallmentID `json:"installment_id"`
			RedirectURL   string              `json:"redirect_url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &decoded))
	require.NotEqual(t, uuid.Nil, decoded.Data.CollectionID, "single repayment must return the durable Collection identity")
	require.Equal(t, installment, decoded.Data.InstallmentID)
	require.NotEmpty(t, decoded.Data.RedirectURL)

	var attempts, claims int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE installment_id=$1 AND purpose='installment_repayment'`, installment).Scan(&attempts))
	require.Zero(t, attempts, "no parallel legacy payment attempt")
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE installment_id=$1 AND batch_id=$2 AND released_at IS NULL`, installment, decoded.Data.CollectionID).Scan(&claims))
	require.Equal(t, 1, claims)
	pending := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/installments", headers: auth, status: http.StatusOK})
	var overview struct {
		Data struct {
			Installments []struct {
				ID                uuid.UUID `json:"id"`
				HasPendingPayment bool      `json:"has_pending_payment"`
			} `json:"installments"`
			Repayment struct {
				HasPendingPayment bool `json:"has_pending_payment"`
			} `json:"repayment"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(pending.Body.Bytes(), &overview))
	assert.True(t, overview.Data.Repayment.HasPendingPayment, "a reserved Collection must be visible as pending in the overview")
	found := false
	for _, item := range overview.Data.Installments {
		if item.ID == installment.UUID() {
			found = true
			assert.True(t, item.HasPendingPayment, "a reserved Collection must be visible on its installment")
		}
	}
	require.True(t, found)
	var snapshot []byte
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT snapshot FROM bnpl.repayment_batches WHERE id=$1", decoded.Data.CollectionID).Scan(&snapshot))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(snapshot, &plan))
	require.Equal(t, principal, plan.TotalMinor)
	require.Len(t, plan.Items, 1)
	require.Equal(t, installment, plan.Items[0].InstallmentID)
	require.NotNil(t, plan.SinglePaymentChannel)
	require.Equal(t, model.GatewayPaymentChannel, *plan.SinglePaymentChannel)
	replayed := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path, headers: auth, body: body, status: http.StatusAccepted})
	require.Contains(t, replayed.Body.String(), decoded.Data.CollectionID.String())
	// The same key does not authorize a different payment channel or contract.
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path, headers: auth, body: `{"payment_channel":"wallet"}`, status: http.StatusConflict})
	other := fmt.Sprintf("/api/v1/contracts/%s/installments/%s/pay", uuid.NewString(), installment.String())
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: other, headers: auth, body: body, status: http.StatusConflict})
	// The shared database claim prevents the batch entrypoint from collecting
	// this exact already-reserved debt with a different idempotency key.
	batchAuth := withHeader(auth, header.IdempotencyKey, uuid.NewString())
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: batchAuth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusConflict})

	var remoteID string
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT financial_collection_payment_id FROM bnpl.repayment_batches WHERE id=$1", decoded.Data.CollectionID).Scan(&remoteID))
	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.AccountingPending))
	_, err := fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, decoded.Data.CollectionID)
	require.NoError(t, err)
	var installmentStatus model.InstallmentStatus
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&installmentStatus))
	require.NotEqual(t, model.PaidInstallmentStatus, installmentStatus)
	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.Succeeded))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, decoded.Data.CollectionID)
	require.NoError(t, err)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, decoded.Data.CollectionID)
	require.NoError(t, err)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&installmentStatus))
	require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", decoded.Data.CollectionID).Scan(&claims))
	require.Equal(t, 1, claims)
	var receiptID uuid.UUID
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT id FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", decoded.Data.CollectionID).Scan(&receiptID))
	history := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/payments", headers: auth, status: http.StatusOK})
	var paymentHistory struct {
		Data []struct {
			ID            uuid.UUID  `json:"id"`
			InstallmentID uuid.UUID  `json:"installment_id"`
			CollectionID  *uuid.UUID `json:"collection_id"`
			ReceiptID     *uuid.UUID `json:"receipt_id"`
			AmountMinor   uint64     `json:"amount_minor"`
			RecordType    string     `json:"record_type"`
			Status        string     `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(history.Body.Bytes(), &paymentHistory))
	found = false
	for _, item := range paymentHistory.Data {
		if item.InstallmentID == installment.UUID() {
			found = true
			assert.Equal(t, "collection_settlement", item.RecordType)
			assert.Equal(t, "succeeded", item.Status)
			assert.Equal(t, principal, item.AmountMinor)
			if assert.NotNil(t, item.CollectionID) {
				assert.Equal(t, decoded.Data.CollectionID, *item.CollectionID)
			}
			if assert.NotNil(t, item.ReceiptID) {
				assert.Equal(t, receiptID, *item.ReceiptID)
			}
			assert.NotEqual(t, uuid.Nil, item.ID)
		}
	}
	assert.True(t, found, "the authoritative posted Collection must appear in customer payment history")
	require.NotContains(t, history.Body.String(), remoteID, "history must not disclose FC technical identities")
	foreign := withHeader(auth, header.AuthSubjectID, uuid.NewString())
	foreignHistory := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/payments", headers: foreign, status: http.StatusOK})
	require.NotContains(t, foreignHistory.Body.String(), decoded.Data.CollectionID.String())
	require.NotContains(t, foreignHistory.Body.String(), receiptID.String())
	terminal := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path, headers: auth, body: body, status: http.StatusAccepted})
	require.Contains(t, terminal.Body.String(), decoded.Data.CollectionID.String())
	require.Contains(t, terminal.Body.String(), "posted")
	require.NotContains(t, terminal.Body.String(), "redirect_url")
}

// Exercise multiple actual installments selected by the customer after normal
// onboarding and purchase, using the production resolver and persisted result.
func TestE2E_MultiInstallmentCollectionProductionWiring(t *testing.T) {
	fx := activateCollectionPurchase(t)
	collectRecognizedInstallments(t, fx, model.PayInInstallmentsCreditKind, 3)
}

func collectRecognizedInstallments(t *testing.T, fx fakeProviderCheckoutFixture, kind model.CreditKind, count int) {
	t.Helper()
	var entitlement model.ExternalMerchantEntitlementID
	var actualKind model.CreditKind
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT financial_merchant_entitlement_id,credit_kind,credit_account_id FROM bnpl.contracts WHERE id=$1 AND status='active'", fx.contractID).Scan(&entitlement, &actualKind, &account))
	require.Equal(t, kind, actualKind)
	require.False(t, entitlement.IsZero())

	rows, err := fx.db.Query(fx.ctx, `SELECT id,principal_amount_minor FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT $2`, fx.contractID, count)
	require.NoError(t, err)
	defer rows.Close()
	var selected []string
	var total uint64
	for rows.Next() {
		var installment model.InstallmentID
		var principal uint64
		require.NoError(t, rows.Scan(&installment, &principal))
		require.Positive(t, principal)
		selected = append(selected, installment.String())
		total += principal
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Len(t, selected, count)
	var before uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&before))
	require.GreaterOrEqual(t, before, total)
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code, permission.InstallmentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	encoded, err := json.Marshal(map[string][]string{"installment_ids": selected})
	require.NoError(t, err)
	const base = "/api/v1/repayment-batches"
	res := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, body: string(encoded), headers: auth, status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID    uuid.UUID `json:"id"`
			Total uint64    `json:"total_amount_minor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	require.Equal(t, total, created.Data.Total)

	var snapshot []byte
	var remoteID, fingerprint string
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT snapshot,financial_collection_payment_id,snapshot_fingerprint FROM bnpl.repayment_batches WHERE id=$1", created.Data.ID).Scan(&snapshot, &remoteID, &fingerprint))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(snapshot, &plan))
	require.NoError(t, plan.Validate())
	require.Len(t, plan.Items, count)
	for _, item := range plan.Items {
		require.Equal(t, kind, item.CreditKind)
		require.Equal(t, entitlement, item.MerchantEntitlementID)
		require.Empty(t, item.FundingShares)
		require.Len(t, item.Components, 1)
		component := item.Components[0]
		require.Equal(t, entitlement.String(), component.FinancialClaimID)
		require.Len(t, component.Allocations, 1)
		allocation := component.Allocations[0]
		require.Nil(t, allocation.FundingShareID)
		require.Equal(t, entitlement.String(), allocation.RecognitionReference)
		require.Equal(t, "bnpl.principal.receivable_recovery", allocation.RuleReference)
		require.Equal(t, "1", allocation.RuleVersion)
	}
	observation, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.Equal(t, remoteID, observation.CollectionPaymentID)
	require.NotNil(t, observation.AcceptedSnapshot)
	require.Equal(t, fingerprint, observation.AcceptedSnapshot.Fingerprint)
	require.Equal(t, total, observation.AcceptedSnapshot.AmountMinor)

	auth[header.IdempotencyKey] = uuid.NewString()
	path := base + "/" + created.Data.ID.String()
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: auth, status: http.StatusAccepted})
	require.Contains(t, response.Body.String(), "redirect_url")
	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.AccountingPending))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	var outstanding uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&outstanding))
	require.Equal(t, before, outstanding, "provider/accounting pending must not release exposure")

	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.Succeeded))
	for i := 0; i < 2; i++ {
		_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
		require.NoError(t, err)
	}
	var settlements, paidAllocations, activeClaims int
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", created.Data.ID).Scan(&settlements))
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations a JOIN bnpl.repayment_batch_settlements s ON s.id=a.settlement_id JOIN bnpl.installments i ON a.installment_id=i.id WHERE s.batch_id=$1 AND i.status='paid'`, created.Data.ID).Scan(&paidAllocations))
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", created.Data.ID).Scan(&activeClaims))
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&outstanding))
	require.Equal(t, 1, settlements)
	require.Equal(t, count, paidAllocations)
	require.Zero(t, activeClaims)
	require.Equal(t, before-total, outstanding)
}
