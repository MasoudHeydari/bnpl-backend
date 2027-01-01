//go:build development && e2e

package e2e_test

import (
	"context"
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

func (f *collectionConcurrentStart) Create(ctx context.Context, input extcollection.CreateInput) (extcollection.Result, error) {
	if f.calls.Add(1) != 1 {
		return f.Client.Create(ctx, input)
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
	const base = "/api/v1/repayments"
	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	invoke := func(path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
		request.Header.Set("Content-Type", "application/json")
		for key, value := range auth {
			request.Header.Set(key, value)
		}
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		return rec
	}
	body := fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String())
	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { firstDone <- invoke(base, body) }()
	select {
	case <-fault.entered:
	case <-ctx.Done():
		t.Fatal("first Start did not reach the deterministic barrier")
	}
	rivalDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { rivalDone <- invoke(base, body) }()
	select {
	case rival := <-rivalDone:
		require.Equal(t, http.StatusAccepted, rival.Code, rival.Body.String())
	case <-ctx.Done():
		t.Fatal("same-key rival did not return while first Start was in flight")
	}
	require.EqualValues(t, 1, fault.calls.Load())
	close(fault.refuse)
	select {
	case first := <-firstDone:
		require.Equal(t, http.StatusServiceUnavailable, first.Code, first.Body.String())
	case <-ctx.Done():
		t.Fatal("definitive result did not complete")
	}

	var batchID uuid.UUID
	require.NoError(t, fx.db.QueryRow(ctx, "SELECT id FROM bnpl.repayment_batches WHERE customer_id=$1", fx.customerID).Scan(&batchID))
	_, _ = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.EqualValues(t, 1, fault.calls.Load())
	_, err = fx.fc.GetBySource(ctx, batchID)
	require.Error(t, err)
	// A fresh explicit same-key retry is still permitted after repair.
	third := invoke("/api/v1/payments/"+batchID.String()+"/retry", "")
	require.Equal(t, http.StatusAccepted, third.Code, third.Body.String())
	require.EqualValues(t, 2, fault.calls.Load())
	remote, err := fx.fc.GetBySource(ctx, batchID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.PaymentIntentID)
	require.NotEmpty(t, remote.PaymentAttemptID)
}
