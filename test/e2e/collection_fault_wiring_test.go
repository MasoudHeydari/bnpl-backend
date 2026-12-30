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

// Hold an actual successful remote Start response at the transport boundary.
// A second worker can recover the already accepted command while the original
// requester is still waiting. No production financial or database path is mocked.
type collectionDelayedStart struct {
	extcollection.Client
	ready  chan extcollection.Result
	resume chan struct{}
	calls  atomic.Int32
}

func (f *collectionDelayedStart) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	result, err := f.Client.Start(ctx, id, key, provider, urls, revision)
	if err != nil || f.calls.Add(1) != 1 {
		return result, err
	}
	select {
	case f.ready <- result:
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
	select {
	case <-f.resume:
		return result, nil
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

func TestE2E_CollectionLateStartAfterRecovery(t *testing.T) {
	fx := activateCollectionPurchase(t)
	transport := &collectionDelayedStart{Client: fx.app.External.CollectionPaymentClient, ready: make(chan extcollection.Result, 1), resume: make(chan struct{})}
	fx.app.External.CollectionPaymentClient = transport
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
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: base, headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted})
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.ID)
	auth[header.IdempotencyKey] = uuid.NewString()
	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, base+"/"+created.Data.ID.String()+"/start", nil).WithContext(ctx)
	for key, value := range auth {
		request.Header.Set(key, value)
	}
	late := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		late <- rec
	}()
	var accepted extcollection.Result
	select {
	case accepted = <-transport.ready:
	case <-ctx.Done():
		t.Fatal("Start did not reach the deterministic response barrier")
	}
	require.NotEmpty(t, accepted.PaymentIntentID)
	// A remote response is still held. Recovery on a separate connection must
	// complete, which also proves the outgoing RPC did not hold the local claim lock.
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, created.Data.ID)
	require.NoError(t, err)
	require.NoError(t, fx.fc.SetCollectionOutcome(accepted.CollectionPaymentID, extcollection.Succeeded))
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, created.Data.ID)
	require.NoError(t, err)
	type state struct {
		status              model.RepaymentBatchStatus
		aggregate, version  int64
		generation          int64
		reason              *string
		exposure            uint64
		settlements, claims int
	}
	read := func() state {
		t.Helper()
		var s state
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status,last_aggregate_revision,version,reconciliation_generation,last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, created.Data.ID).Scan(&s.status, &s.aggregate, &s.version, &s.generation, &s.reason))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&s.exposure))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, created.Data.ID).Scan(&s.settlements))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&s.claims))
		return s
	}
	posted := read()
	require.Equal(t, model.PostedRepaymentBatchStatus, posted.status)
	require.Greater(t, posted.aggregate, accepted.AggregateRevision)
	require.Equal(t, before-principal, posted.exposure)
	require.Equal(t, 1, posted.settlements)
	require.Zero(t, posted.claims)
	close(transport.resume)
	select {
	case result := <-late:
		require.NotContains(t, result.Body.String(), "redirect_url")
		require.Contains(t, []int{http.StatusAccepted, http.StatusConflict, http.StatusInternalServerError}, result.Code, result.Body.String())
	case <-ctx.Done():
		t.Fatal("late response did not finish")
	}
	require.Equal(t, posted, read(), "late response cannot overwrite a newer authoritative commit or retry fence")
	require.EqualValues(t, 1, transport.calls.Load())
}

// Hold the first Start's definitive rejection until the due worker has committed
// its short reservation. The worker's first Get is held before returning the
// authoritative never-bound observation, so the exact interleaving is explicit.
type collectionStartClaimRace struct {
	extcollection.Client
	startEntered chan struct{}
	rejectStart  chan struct{}
	getEntered   chan struct{}
	resumeGet    chan struct{}
	startCalls   atomic.Int32
	getCalls     atomic.Int32
}

func (f *collectionStartClaimRace) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	if f.startCalls.Add(1) != 1 {
		return f.Client.Start(
			ctx,
			id,
			key,
			provider,
			urls,
			revision,
		)
	}

	close(f.startEntered)
	select {
	case <-f.rejectStart:
		return extcollection.Result{}, collectiongrpc.MapCollectionCommandError(nil, "test.start", status.Error(codes.FailedPrecondition, "synthetic definitive refusal"))
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

func (f *collectionStartClaimRace) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	result, err := f.Client.GetByID(ctx, id)
	if err != nil {
		return result, err
	}

	if f.startCalls.Load() == 0 || f.getCalls.Add(1) != 1 {
		return result, nil
	}

	close(f.getEntered)
	select {
	case <-f.resumeGet:
		return result, nil
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

func TestE2E_CollectionStartDefinitiveRejectionAfterWorkerClaim(t *testing.T) {
	fx := activateCollectionPurchase(t)
	fault := &collectionStartClaimRace{
		Client:       fx.app.External.CollectionPaymentClient,
		startEntered: make(chan struct{}),
		rejectStart:  make(chan struct{}),
		getEntered:   make(chan struct{}),
		resumeGet:    make(chan struct{}),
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
	require.NotEqual(t, uuid.Nil, created.Data.ID)

	ctx, cancel := context.WithTimeout(fx.ctx, 25*time.Second)
	defer cancel()
	auth[header.IdempotencyKey] = uuid.NewString()
	request := httptest.NewRequest(http.MethodPost, base+"/"+created.Data.ID.String()+"/start", nil).WithContext(ctx)
	for key, value := range auth {
		request.Header.Set(key, value)
	}
	apiDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		fx.engine.ServeHTTP(rec, request)
		apiDone <- rec
	}()
	select {
	case <-fault.startEntered:
	case <-ctx.Done():
		t.Fatal("first Start did not reach the transport barrier")
	}

	var startingVersion, startingGeneration int64
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT version,reconciliation_generation FROM bnpl.repayment_batches WHERE id=$1`, created.Data.ID).Scan(&startingVersion, &startingGeneration))
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- fx.app.UseCases.RepaymentBatch.ReconcileDue(ctx, 10)
	}()
	// A corrected scheduler may reserve the in-flight command and keep the
	// worker from claiming it. Otherwise the worker must reach Get first.
	workerFinished := false
	select {
	case <-fault.getEntered:
		var claimedVersion, claimedGeneration int64
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT version,reconciliation_generation FROM bnpl.repayment_batches WHERE id=$1`, created.Data.ID).Scan(&claimedVersion, &claimedGeneration))
		require.Greater(t, claimedGeneration, startingGeneration)
		require.GreaterOrEqual(t, claimedVersion, startingVersion)
	case err := <-workerDone:
		require.NoError(t, err)
		workerFinished = true
	case <-ctx.Done():
		t.Fatal("worker did not complete or reach the Get barrier")
	}

	close(fault.rejectStart)
	select {
	case rec := <-apiDone:
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	case <-ctx.Done():
		t.Fatal("first Start rejection did not complete")
	}
	var reason *string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, created.Data.ID).Scan(&reason))
	close(fault.resumeGet)
	if !workerFinished {
		select {
		case <-workerDone:
		case <-ctx.Done():
			t.Fatal("worker did not complete")
		}
	}
	if reason == nil || *reason != "start_permanent_failed_precondition" || fault.startCalls.Load() != 1 {
		t.Errorf("definitive rejection lost or Start replayed: reason=%v start_calls=%d", reason, fault.startCalls.Load())
	}
	remote, err := fx.fc.GetBySource(ctx, created.Data.ID)
	require.NoError(t, err)
	require.Empty(t, remote.PaymentIntentID)
	var claims int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, created.Data.ID).Scan(&claims))
	require.Equal(t, 1, claims)
}
