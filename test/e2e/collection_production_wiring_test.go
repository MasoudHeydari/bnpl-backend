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
	fx := confirmOnboardedFakeProviderCheckout(t, func(cfg *config.Config) {
		// Collection Start requires an explicit provider and trusted return URL.
		// This fixture selects the existing Development sandbox, not a live bank.
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sandbox_payment"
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
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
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
