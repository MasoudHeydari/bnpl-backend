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
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

type collectionPrepareRefusalBarrier struct {
	extcollection.Client
	prepareEntered chan uuid.UUID
	rejectPrepare  chan struct{}
	sourceEntered  chan struct{}
	resumeSource   chan struct{}
	prepareCalls   atomic.Int32
	sourceCalls    atomic.Int32
}

func (b *collectionPrepareRefusalBarrier) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	if b.prepareCalls.Add(1) != 1 {
		return b.Client.Prepare(ctx, plan, key)
	}

	select {
	case b.prepareEntered <- plan.ID:
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
	select {
	case <-b.rejectPrepare:
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.prepare", status.Error(codes.FailedPrecondition, "synthetic definitive refusal"))
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

func (b *collectionPrepareRefusalBarrier) GetBySource(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	r, err := b.Client.GetBySource(ctx, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) && b.sourceCalls.Add(1) == 1 {
		close(b.sourceEntered)
		select {
		case <-b.resumeSource:
		case <-ctx.Done():
			return extcollection.Result{}, ctx.Err()
		}
	}
	return r, err
}

// The due worker has loaded an unresolved batch and FC returned NotFound
// before the API receives a definitive rejection. Resuming this stale Get
// observation must not authorize another Prepare.
func TestE2E_CollectionPrepareDefinitiveRefusalAfterWorkerLookup(t *testing.T) {
	fx := activateCollectionPurchase(t)
	fault := &collectionPrepareRefusalBarrier{
		Client:         fx.app.External.CollectionPaymentClient,
		prepareEntered: make(chan uuid.UUID, 1),
		rejectPrepare:  make(chan struct{}),
		sourceEntered:  make(chan struct{}),
		resumeSource:   make(chan struct{}),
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
	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/repayment-batches", strings.NewReader(fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()))).WithContext(ctx)
	for key, value := range auth {
		request.Header.Set(key, value)
	}
	request.Header.Set("Content-Type", "application/json")
	apiDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		apiDone <- rec
	}()
	var batchID uuid.UUID
	select {
	case batchID = <-fault.prepareEntered:
	case <-ctx.Done():
		t.Fatal("API Prepare did not reach deterministic rejection barrier")
	}
	require.NotEqual(t, uuid.Nil, batchID)
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- fx.app.UseCases.RepaymentBatch.ReconcileDue(ctx, 10)
	}()
	workerFinished := false
	select {
	case <-fault.sourceEntered:
	case err := <-workerDone:
		require.NoError(t, err)
		workerFinished = true
	case <-ctx.Done():
		t.Fatal("worker did not reach source lookup or skip the in-flight command")
	}
	close(fault.rejectPrepare)
	select {
	case result := <-apiDone:
		require.Contains(t, []int{http.StatusAccepted, http.StatusServiceUnavailable}, result.Code, result.Body.String())
	case <-ctx.Done():
		t.Fatal("definitive Prepare rejection did not complete")
	}
	var firstReason *string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, batchID).Scan(&firstReason))
	require.NotNil(t, firstReason)
	require.Equal(t, "prepare_permanent_failed_precondition", *firstReason)

	close(fault.resumeSource)
	if !workerFinished {
		select {
		case <-workerDone:
		case <-ctx.Done():
			t.Fatal("worker did not complete")
		}
	}
	require.EqualValues(t, 1, fault.prepareCalls.Load(), "stale GetBySource NotFound may not authorize Prepare after definitive refusal")
	_, err = fx.fc.GetBySource(ctx, batchID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "FC must have no accepted snapshot, got %v", err)
	var reason *string
	var claims int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, batchID).Scan(&reason))
	require.NotNil(t, reason)
	require.Equal(t, *firstReason, *reason)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, batchID).Scan(&claims))
	require.Equal(t, 1, claims)
}
