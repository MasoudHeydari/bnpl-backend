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

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// The wrapper only synchronizes the production scheduling write; all mutations
// still execute the real PostgreSQL repository in the caller-owned transaction.
type collectionHealthyStartScheduleBarrier struct {
	repo.RepaymentBatch
	target  uuid.UUID
	entered chan struct{}
	resume  chan struct{}
	once    atomic.Bool
}

type collectionHealthyStartScheduleQueryer struct {
	repo.RepaymentBatchTxQueryer
	owner *collectionHealthyStartScheduleBarrier
}

func (b *collectionHealthyStartScheduleBarrier) Tx(tx repo.Tx) repo.RepaymentBatchTxQueryer {
	return collectionHealthyStartScheduleQueryer{RepaymentBatchTxQueryer: b.RepaymentBatch.Tx(tx), owner: b}
}

func (q collectionHealthyStartScheduleQueryer) Advance(ctx context.Context, id uuid.UUID, version int64, next model.RepaymentBatchStatus, financialID *string, revision int64, poll *time.Time, reason *string, at time.Time, healthy bool) (repo.RepaymentBatchRow, error) {
	if id == q.owner.target && next == model.ReconcilingRepaymentBatchStatus && healthy && q.owner.once.CompareAndSwap(false, true) {
		close(q.owner.entered)
		select {
		case <-q.owner.resume:
		case <-ctx.Done():
			return repo.RepaymentBatchRow{}, ctx.Err()
		}
	}

	return q.RepaymentBatchTxQueryer.Advance(
		ctx,
		id,
		version,
		next,
		financialID,
		revision,
		poll,
		reason,
		at,
		healthy,
	)
}

type collectionHealthyStartGetBarrier struct {
	extcollection.Client
	started    atomic.Bool
	getEntered chan struct{}
	getResume  chan struct{}
	getOnce    atomic.Bool
}

func (b *collectionHealthyStartGetBarrier) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	r, err := b.Client.Start(
		ctx,
		id,
		key,
		provider,
		urls,
		revision,
	)
	if err == nil {
		b.started.Store(true)
	}
	return r, err
}

func (b *collectionHealthyStartGetBarrier) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	r, err := b.Client.GetByID(ctx, id)
	if err == nil && b.started.Load() && b.getOnce.CompareAndSwap(false, true) {
		close(b.getEntered)
		select {
		case <-b.getResume:
		case <-ctx.Done():
			return extcollection.Result{}, ctx.Err()
		}
	}
	return r, err
}

func TestE2E_CollectionAcceptedStartSurvivesQueueClaim(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&installment))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	createdResponse := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createdResponse.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)

	scheduleBarrier := &collectionHealthyStartScheduleBarrier{
		RepaymentBatch: fx.app.Repos.RepaymentBatch,
		target:         created.Data.ID,
		entered:        make(chan struct{}),
		resume:         make(chan struct{}),
	}
	getBarrier := &collectionHealthyStartGetBarrier{
		Client:     fx.app.External.CollectionPaymentClient,
		getEntered: make(chan struct{}),
		getResume:  make(chan struct{}),
	}
	fx.app.Repos.RepaymentBatch = scheduleBarrier
	fx.app.External.CollectionPaymentClient = getBarrier
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)

	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	auth[header.IdempotencyKey] = uuid.NewString()
	request := httptest.NewRequest(http.MethodPost, base+"/"+created.Data.ID.String()+"/start", nil).WithContext(ctx)
	for key, val := range auth {
		request.Header.Set(key, val)
	}
	apiDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		apiDone <- rec
	}()
	select {
	case <-scheduleBarrier.entered:
	case <-ctx.Done():
		t.Fatal("valid Start did not reach its healthy scheduling write")
	}

	workerDone := make(chan error, 1)
	go func() {
		workerDone <- fx.app.UseCases.RepaymentBatch.ReconcileDue(ctx, 10)
	}()
	workerFinished := false
	select {
	case <-getBarrier.getEntered:
		// A scheduling-only reservation committed after the API observed FC.
	case err := <-workerDone:
		// A corrected implementation may hold the row lock and its due
		// worker correctly skips that lock; no interleaving is then possible.
		require.NoError(t, err)
		workerFinished = true
	case <-ctx.Done():
		t.Fatal("worker neither claimed the batch nor skipped the scheduling lock")
	}
	close(scheduleBarrier.resume)
	var reply *httptest.ResponseRecorder
	select {
	case reply = <-apiDone:
	case <-ctx.Done():
		t.Fatal("valid Start response did not complete")
	}
	close(getBarrier.getResume)
	if !workerFinished {
		select {
		case err := <-workerDone:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal("worker did not complete")
		}
	}
	require.Equal(t, http.StatusAccepted, reply.Code, reply.Body.String())
	require.Contains(t, reply.Body.String(), "redirect_url")
	remote, err := fx.fc.GetBySource(ctx, created.Data.ID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.PaymentIntentID)
}
