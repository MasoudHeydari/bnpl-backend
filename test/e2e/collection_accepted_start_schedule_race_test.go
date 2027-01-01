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
	if next == model.RequiresActionRepaymentBatchStatus && healthy && q.owner.once.CompareAndSwap(false, true) {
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

func TestE2E_CollectionAcceptedStartSurvivesQueueClaim(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT id FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, fx.contractID).Scan(&installment))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayments"
	scheduleBarrier := &collectionHealthyStartScheduleBarrier{
		RepaymentBatch: fx.app.Repos.RepaymentBatch,
		entered:        make(chan struct{}),
		resume:         make(chan struct{}),
	}
	fx.app.Repos.RepaymentBatch = scheduleBarrier
	var err error
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.engine = newFakeProviderEngine(t, fx.app)

	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, base, strings.NewReader(fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()))).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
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
	case resp := <-apiDone:
		t.Fatalf("Create returned before scheduling barrier: %d %s", resp.Code, resp.Body.String())
	case <-ctx.Done():
		t.Fatal("valid Create did not reach its healthy scheduling write")
	}

	workerDone := make(chan error, 1)
	go func() {
		workerDone <- fx.app.UseCases.RepaymentBatch.ReconcileDue(ctx, 10)
	}()
	// The Create application holds its root lock while committing the healthy
	// schedule. The actual due worker must skip the locked root, not block.
	select {
	case err := <-workerDone:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("worker did not skip the scheduling lock")
	}
	close(scheduleBarrier.resume)
	var reply *httptest.ResponseRecorder
	select {
	case reply = <-apiDone:
	case <-ctx.Done():
		t.Fatal("valid Create response did not complete")
	}
	require.Equal(t, http.StatusAccepted, reply.Code, reply.Body.String())
	require.Contains(t, reply.Body.String(), "redirect_url")
	var created struct {
		Data struct {
			Payment struct {
				ID uuid.UUID `json:"id"`
			} `json:"payment"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.Payment.ID)
	remote, err := fx.fc.GetBySource(ctx, created.Data.Payment.ID)
	require.NoError(t, err)
	require.NotEmpty(t, remote.PaymentIntentID)
}
