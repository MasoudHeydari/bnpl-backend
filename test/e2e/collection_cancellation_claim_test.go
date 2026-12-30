//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_CollectionClaimBlocksCancellationBeforeStateChange(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code, permission.ContractsCancelSelf.Code}, ","))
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
	remote, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.AccountingPending))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	cancelPath := "/api/v1/contracts/" + fx.contractID.String() + "/cancel"
	auth[header.IdempotencyKey] = uuid.NewString()
	const cancelBody = `{"reason":"customer_requested"}`
	// Normal runtime still denies new customer cancellation; exercise the
	// pre-existing explicit test-only initiation configuration as the other
	// real cancellation integration tests do. No production policy changes.
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: cancelPath, headers: auth, body: cancelBody, status: http.StatusServiceUnavailable})
	fx.app.UseCases.Contract.CancellationSaga.AllowInitiation = true
	defer func() { fx.app.UseCases.Contract.CancellationSaga.AllowInitiation = false }()
	req := httptest.NewRequest(http.MethodPost, cancelPath, strings.NewReader(cancelBody))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range auth {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	fx.engine.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	var state model.ContractStatus
	var claims, sagas, settlements int
	var exposure uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.contracts WHERE id=$1`, fx.contractID).Scan(&state))
	assert.Equal(t, model.ActiveContractStatus, state, "a pending Collection claim must not leave the contract unusably canceling")
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.saga_instances WHERE subject_id=$1 AND saga_type='contract_cancellation_request'`, fx.contractID.String()).Scan(&sagas))
	assert.Zero(t, sagas)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&claims))
	require.Equal(t, 1, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	require.Equal(t, before, exposure)
	// Authoritative late accounting must still be applied once, with the
	// original obligation and claim preserved until that commit.
	require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	assert.NoError(t, err)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	assert.NoError(t, err)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&settlements))
	assert.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&claims))
	assert.Zero(t, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
	assert.Equal(t, before-principal, exposure)
}
