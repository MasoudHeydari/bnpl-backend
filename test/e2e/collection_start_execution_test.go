//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

type collectionConcurrentStart struct {
	extcollection.Client
	entered chan struct{}
	refuse  chan struct{}
	calls   atomic.Int32
}

func (f *collectionConcurrentStart) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	if f.calls.Add(1) != 1 {
		return f.Client.Start(
			ctx,
			id,
			key,
			provider,
			urls,
			revision,
		)
	}

	close(f.entered)
	select {
	case <-f.refuse:
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.start", status.Error(codes.FailedPrecondition, "synthetic definitive refusal"))
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

// Two actual HTTP calls with the same financial command identity must not
// simultaneously send Start. After a definite rejection, only a fresh explicit
// same-key request may authorize another dispatch.
func TestE2E_CollectionConcurrentStartAndExplicitRetry(t *testing.T) {
	fx := activateCollectionPurchase(t)
	fault := &collectionConcurrentStart{
		Client:  fx.app.External.CollectionPaymentClient,
		entered: make(chan struct{}),
		refuse:  make(chan struct{}),
	}
	fx.app.External.CollectionPaymentClient = fault
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)

	var installment model.InstallmentID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&installment))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))

	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	auth[header.IdempotencyKey] = uuid.NewString()
	path := base + "/" + created.Data.ID.String() + "/start"
	invoke := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx)
		for key, value := range auth {
			request.Header.Set(key, value)
		}
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		return rec
	}
	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { firstDone <- invoke() }()
	select {
	case <-fault.entered:
	case <-ctx.Done():
		t.Fatal("first Start did not reach the deterministic barrier")
	}
	rivalDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { rivalDone <- invoke() }()
	select {
	case rival := <-rivalDone:
		require.Equal(t, http.StatusServiceUnavailable, rival.Code, rival.Body.String())
	case <-ctx.Done():
		t.Fatal("same-key rival did not return while first Start was in flight")
	}
	require.EqualValues(t, 1, fault.calls.Load())
	close(fault.refuse)
	select {
	case first := <-firstDone:
		require.Equal(t, http.StatusConflict, first.Code, first.Body.String())
	case <-ctx.Done():
		t.Fatal("definitive result did not complete")
	}

	result, err := fx.app.UseCases.RepaymentBatch.Reconcile(ctx, created.Data.ID)
	require.NoError(t, err)
	require.Equal(t, extcollection.Prepared, result.Status)
	require.EqualValues(t, 1, fault.calls.Load())
	remote, err := fx.fc.GetBySource(ctx, created.Data.ID)
	require.NoError(t, err)
	require.Empty(t, remote.PaymentIntentID)

	// A fresh explicit same-key retry is still permitted after repair.
	third := invoke()
	require.Equal(t, http.StatusAccepted, third.Code, third.Body.String())
	require.EqualValues(t, 2, fault.calls.Load())
	remote, err = fx.fc.GetBySource(ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.PaymentIntentID)
	require.NotEmpty(t, remote.PaymentAttemptID)
}
