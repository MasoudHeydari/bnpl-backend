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

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// A test-only external transport fault over the real FC simulator. The
// production BNPL resolver, usecases, repositories and HTTP wiring stay intact.
type collectionTransportFault struct {
	extcollection.Client
	prepareCalls atomic.Int32
	startCalls   atomic.Int32
}

func (f *collectionTransportFault) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	f.prepareCalls.Add(1)
	result, err := f.Client.Prepare(ctx, plan, key)
	if err == nil && f.prepareCalls.Load() == 1 {
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.prepare", status.Error(codes.DeadlineExceeded, "synthetic lost acknowledgement"))
	}
	return result, err
}

func (f *collectionTransportFault) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	n := f.startCalls.Add(1)
	if n == 1 {
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.start", status.Error(codes.FailedPrecondition, "synthetic readiness unavailable"))
	}
	result, err := f.Client.Start(ctx, id, key, provider, urls, revision)
	if err == nil && n == 2 {
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.start", status.Error(codes.DeadlineExceeded, "synthetic lost acknowledgement"))
	}
	return result, err
}

// Prepare and Start acknowledgements can be lost while the exact remote
// command remains committed. A readiness refusal alone must not release the
// claim, create a fallback attempt, or repeatedly invoke Start.
func TestE2E_CollectionTransportFaultRecovery(t *testing.T) {
	fx := activateCollectionPurchase(t)
	fault := &collectionTransportFault{Client: fx.app.External.CollectionPaymentClient}
	fx.app.External.CollectionPaymentClient = fault
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)

	var installment model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	body := fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String())
	res := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: body, status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID     uuid.UUID `json:"id"`
			Status string    `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	require.Equal(t, "reconciling", created.Data.Status)
	remote, err := fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.CollectionPaymentID)
	replayed := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: body, status: http.StatusAccepted})
	require.Contains(t, replayed.Body.String(), created.Data.ID.String())
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, fault.prepareCalls.Load())
	path := base + "/" + created.Data.ID.String()
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: auth, status: http.StatusConflict})
	var claims, attempts int
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", created.Data.ID).Scan(&claims))
	require.Equal(t, 1, claims)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, fault.startCalls.Load())
	remote, err = fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.Empty(t, remote.PaymentIntentID)
	// Explicit exact retry: FC commits one intent, but its acknowledgement is lost.
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: auth, status: http.StatusInternalServerError})
	require.EqualValues(t, 2, fault.startCalls.Load())
	remote, err = fx.fc.GetBySource(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.PaymentIntentID)
	require.NotEmpty(t, remote.PaymentAttemptID)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
	require.NoError(t, err)
	view := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodGet, path: path, headers: auth, status: http.StatusOK})
	require.Contains(t, view.Body.String(), "redirect_url")
	require.EqualValues(t, 2, fault.startCalls.Load())
	other := withHeader(auth, header.IdempotencyKey, uuid.NewString())
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: path + "/start", headers: other, status: http.StatusConflict})
	require.EqualValues(t, 2, fault.startCalls.Load())
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE installment_id=$1 AND purpose='installment_repayment'", installment).Scan(&attempts))
	require.Zero(t, attempts)
	var exposure uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Equal(t, before, exposure)
	require.NoError(t, fx.fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
	for i := 0; i < 2; i++ {
		_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.ID)
		require.NoError(t, err)
	}
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	var roots, settlements int
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batches WHERE customer_id=$1", fx.customerID).Scan(&roots))
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", created.Data.ID).Scan(&settlements))
	require.Equal(t, 1, roots)
	require.Equal(t, 1, settlements)
}
