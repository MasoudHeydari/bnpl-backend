//go:build development && e2e

package e2e_test

import (
	"context"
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
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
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

// The interruption is at the transport boundary before the first Prepare
// reaches FC. The original production transaction and claim are durable.
type collectionPrepareInterrupted struct {
	extcollection.Client
	interrupted bool
}

func (f *collectionPrepareInterrupted) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	if !f.interrupted {
		f.interrupted = true
		return extcollection.Result{}, context.DeadlineExceeded
	}

	return f.Client.Prepare(ctx, plan, key)
}

func TestE2E_CollectionCancellationClaimOrdering(t *testing.T) {
	for _, cancelFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("cancel-first=%t", cancelFirst), func(t *testing.T) {
			fx := activateCollectionPurchase(t)
			transport := &collectionPrepareInterrupted{Client: fx.app.External.CollectionPaymentClient}
			fx.app.External.CollectionPaymentClient = transport
			var err error
			fx.app.UseCases, err = fx.app.NewUseCases()
			require.NoError(t, err)
			fx.engine = newFakeProviderEngine(t, fx.app)
			fx.app.UseCases.Contract.CancellationSaga.AllowInitiation = true
			defer func() { fx.app.UseCases.Contract.CancellationSaga.AllowInitiation = false }()

			var installment model.InstallmentID
			var principal, before uint64
			var account model.CreditAccountID
			require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))

			auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code, permission.ContractsCancelSelf.Code}, ","))
			send := func(path, body string, headers map[string]string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				for key, value := range headers {
					req.Header.Set(key, value)
				}
				rec := httptest.NewRecorder()
				fx.engine.ServeHTTP(rec, req)
				return rec
			}
			create := func() *httptest.ResponseRecorder {
				headers := withHeader(auth, header.IdempotencyKey, uuid.NewString())
				return send("/api/v1/repayment-batches", fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), headers)
			}
			cancel := func() *httptest.ResponseRecorder {
				headers := withHeader(auth, header.IdempotencyKey, uuid.NewString())
				return send("/api/v1/contracts/"+fx.contractID.String()+"/cancel", `{"reason":"customer_requested"}`, headers)
			}

			if cancelFirst {
				canceled := cancel()
				require.Contains(t, []int{http.StatusAccepted, http.StatusOK}, canceled.Code, canceled.Body.String())
				var state model.ContractStatus
				require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.contracts WHERE id=$1", fx.contractID).Scan(&state))
				require.Contains(t, []model.ContractStatus{model.CancelingContractStatus, model.CanceledContractStatus}, state)
				rejected := create()
				require.GreaterOrEqual(t, rejected.Code, 400, rejected.Body.String())
				require.False(t, transport.interrupted, "rejected Collection never reached external Prepare")
				var roots, claims, paidEffects int
				require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batches WHERE customer_id=$1", fx.customerID).Scan(&roots))
				require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE installment_id=$1 AND released_at IS NULL", installment).Scan(&claims))
				require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND reference_id=$2 AND reason_code='installment_paid'", account, installment).Scan(&paidEffects))
				require.Zero(t, roots)
				require.Zero(t, claims)
				require.Zero(t, paidEffects)
				return
			}

			response := create()
			require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
			var created struct {
				Data struct {
					ID uuid.UUID `json:"id"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
			batch := created.Data.ID
			require.NotEqual(t, uuid.Nil, batch)
			require.True(t, transport.interrupted)
			_, err = fx.fc.GetBySource(fx.ctx, batch)
			require.Error(t, err, "the first prepare was interrupted before external acceptance")
			var claims int
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", batch).Scan(&claims))
			require.Equal(t, 1, claims)
			blocked := cancel()
			require.Equal(t, http.StatusConflict, blocked.Code, blocked.Body.String())
			_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, batch)
			require.NoError(t, err)
			headers := withHeader(auth, header.IdempotencyKey, uuid.NewString())
			start := send("/api/v1/repayment-batches/"+batch.String()+"/start", "", headers)
			require.Equal(t, http.StatusAccepted, start.Code, start.Body.String())
			remote, err := fx.fc.GetBySource(fx.ctx, batch)
			require.NoError(t, err)
			require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
			_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, batch)
			require.NoError(t, err)
			cancelAfter := cancel()
			require.Contains(t, []int{http.StatusAccepted, http.StatusConflict, http.StatusServiceUnavailable}, cancelAfter.Code, cancelAfter.Body.String())
			var status model.ContractStatus
			var paid model.InstallmentStatus
			var settlements, effects int
			var exposure uint64
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.contracts WHERE id=$1", fx.contractID).Scan(&status))
			require.NotEqual(t, model.CanceledContractStatus, status, "published complete-cancel operation cannot reverse a collected installment without FC authority")
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&paid))
			require.Equal(t, model.PaidInstallmentStatus, paid)
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", batch).Scan(&settlements))
			require.Equal(t, 1, settlements)
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND reference_id=$2 AND reason_code='installment_paid'", account, installment).Scan(&effects))
			require.Equal(t, 1, effects)
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
			require.Equal(t, before-principal, exposure)
			require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", batch).Scan(&claims))
			require.Zero(t, claims)
		})
	}
}
