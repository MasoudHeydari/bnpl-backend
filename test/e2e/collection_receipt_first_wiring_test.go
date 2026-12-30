//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// The buyer explicitly admits and replaces a SEP attempt through HTTP. A later
// committed receipt from the historical attempt, not the currently selected
// replacement, is the economic authority for the actual Collection.
func TestE2E_CollectionReceiptFirstThroughHTTP(t *testing.T) {
	fx := activateCollectionPurchaseWithProvider(t, "sep")
	var installment model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	res := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	path := base + "/" + created.Data.ID.String()
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: auth, status: http.StatusAccepted})
	original, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEmpty(t, original.PaymentAttemptID)
	require.NoError(t, fx.fc.SetCollectionSEPVerifyEvidence(original.CollectionPaymentID, original.PaymentIntentID, original.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	view := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodGet, path: path, headers: auth, status: http.StatusOK})
	var statusView struct {
		Data struct {
			Retry struct {
				SelectionID uuid.UUID `json:"selection_id"`
			} `json:"sep_retry"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(view.Body.Bytes(), &statusView))
	require.NotEqual(t, uuid.Nil, statusView.Data.Retry.SelectionID)
	mode := model.SepRetryNeverDispatched
	retryBody, err := json.Marshal(map[string]any{"selection_id": statusView.Data.Retry.SelectionID, "mode": mode, "disclosure_version": mode.DisclosureVersion(), "customer_confirmed_retry": true})
	require.NoError(t, err)
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/retry", headers: auth, body: string(retryBody), status: http.StatusAccepted})
	replacement, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEqual(t, original.PaymentAttemptID, replacement.PaymentAttemptID)
	require.NotEqual(t, original.PaymentIntentID, replacement.PaymentIntentID)
	var exposure uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Equal(t, before, exposure)
	require.NoError(t, fx.fc.RecordCollectionSEPAccounting(original.CollectionPaymentID, original.PaymentIntentID, original.PaymentAttemptID))
	for i := 0; i < 2; i++ {
		_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
		require.NoError(t, err)
	}
	posted, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotNil(t, posted.ReceiptFirstAccounting)
	require.Equal(t, original.PaymentAttemptID, posted.ReceiptFirstAccounting.AppliedPaymentAttemptID)
	require.Equal(t, replacement.PaymentAttemptID, posted.PaymentAttemptID)
	var receipt, evidence string
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT primary_receipt_id,posting_evidence::text FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", created.Data.ID).Scan(&receipt, &evidence))
	require.Equal(t, posted.ReceiptFirstAccounting.ReceiptID, receipt)
	require.Contains(t, evidence, original.PaymentAttemptID)
	require.NotContains(t, evidence, replacement.PaymentAttemptID)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	var settlements, attempts int
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", created.Data.ID).Scan(&settlements))
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE installment_id=$1 AND purpose='installment_repayment'", installment).Scan(&attempts))
	require.Equal(t, 1, settlements)
	require.Zero(t, attempts)
}
