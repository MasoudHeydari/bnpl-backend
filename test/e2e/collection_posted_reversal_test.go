//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// The read-only wire fixture returns canonical Get evidence for the real
// accepted snapshot. No monetary RPC can silently succeed against this server.
type reversalCollectionServer struct {
	pb.UnimplementedCollectionPaymentServiceServer
	response            atomic.Pointer[pb.CollectionPaymentStatusResponse]
	additionalResponses map[string]*pb.CollectionPaymentStatusResponse
	unavailable         atomic.Bool
	blocked             atomic.Bool
	ready               chan struct{}
	proceed             chan struct{}
	unexpectedCommands  atomic.Int32
	getCalls            atomic.Int32
}

func (s *reversalCollectionServer) GetCollectionPayment(ctx context.Context, request *pb.GetCollectionPaymentRequest) (*pb.CollectionPaymentStatusResponse, error) {
	s.getCalls.Add(1)
	response := s.response.Load()
	if request.GetCollectionPaymentId() != response.GetSnapshot().GetCollectionPaymentId() {
		response = s.additionalResponses[request.GetCollectionPaymentId()]
	}

	if response == nil || len(metadata.ValueFromIncomingContext(ctx, "x-correlation-id")) != 1 {
		return nil, status.Error(codes.InvalidArgument, "wrong snapshot or correlation identity")
	}

	if s.unavailable.Load() {
		return nil, status.Error(codes.DeadlineExceeded, "isolated FC read timeout")
	}

	if s.blocked.Load() {
		select {
		case s.ready <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-s.proceed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	return response, nil
}

func connectReversalObservationServer(t *testing.T, fx fakeProviderCheckoutFixture, response *pb.CollectionPaymentStatusResponse, additional ...*pb.CollectionPaymentStatusResponse) *reversalCollectionServer {
	t.Helper()
	localServer := &reversalCollectionServer{ready: make(chan struct{}, 2), proceed: make(chan struct{})}
	localServer.response.Store(response)
	localServer.additionalResponses = make(map[string]*pb.CollectionPaymentStatusResponse, len(additional))
	for _, other := range additional {
		localServer.additionalResponses[other.GetSnapshot().GetCollectionPaymentId()] = other
	}
	listener := bufconn.Listen(1024 * 1024)
	server := grpcclient.NewServer(grpcclient.UnaryInterceptor(func(ctx context.Context, req any, info *grpcclient.UnaryServerInfo, handler grpcclient.UnaryHandler) (any, error) {
		if info.FullMethod != pb.CollectionPaymentService_GetCollectionPayment_FullMethodName {
			localServer.unexpectedCommands.Add(1)
		}

		return handler(ctx, req)
	}))
	pb.RegisterCollectionPaymentServiceServer(server, localServer)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := listener.Close(); err != nil {
			require.ErrorIs(t, err, net.ErrClosed)
		}

		select {
		case err := <-served:
			require.True(t, err == nil || errors.Is(err, grpcclient.ErrServerStopped) || errors.Is(err, net.ErrClosed), "unexpected gRPC server error: %v", err)
		case <-time.After(time.Second):
			t.Error("isolated gRPC server did not stop")
		}
	})
	conn, err := grpcclient.NewClient(
		"passthrough:///posted-reversal-local",
		grpcclient.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpcclient.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	fx.app.External.CollectionPaymentClient, err = collectiongrpc.New(conn, 10*time.Second, fx.app.Infrastructure.Logger)
	require.NoError(t, err)
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)

	return localServer
}

func canonicalReversalResponse(t *testing.T, plan collectionpayment.Plan, remote extcollection.Result, key, reversalID string) *pb.CollectionPaymentStatusResponse {
	t.Helper()
	wire, err := collectiongrpc.WirePlan(plan, key)
	require.NoError(t, err)
	require.NotNil(t, remote.AcceptedSnapshot)
	require.NotNil(t, remote.ProviderPaidAt)
	observedAt := remote.ProviderPaidAt.Add(time.Minute)
	if remote.PostedAt != nil {
		observedAt = remote.PostedAt.Add(time.Minute)
	}

	response := &pb.CollectionPaymentStatusResponse{
		Snapshot: &pb.CollectionPaymentSnapshot{
			CollectionPaymentId: remote.CollectionPaymentID,
			Source:              wire.Source, PayerCustomerId: wire.PayerCustomerId,
			ObligorCustomerId: wire.ObligorCustomerId, Description: wire.Description,
			Items: wire.Items, PaymentAmount: wire.PaymentAmount,
			AcceptedAt: timestamppb.New(remote.AcceptedSnapshot.AcceptedAt),
			ExpiresAt:  timestamppb.New(remote.AcceptedSnapshot.ExpiresAt), Revision: remote.SnapshotRevision,
		},
		Status:            pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_BANK_REVERSED,
		ProviderOutcome:   pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_REVERSED,
		PostingOutcome:    pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSAL_PENDING,
		AggregateRevision: remote.AggregateRevision + 1,
		PaymentIntentId:   &remote.PaymentIntentID, PaymentAttemptId: &remote.PaymentAttemptID,
		PaymentSessionId: &remote.PaymentSessionID, ProviderPaidAt: timestamppb.New(*remote.ProviderPaidAt),
		PostedAt: nil,
		BankReversals: []*pb.CollectionBankReversal{{
			ReversalId: reversalID, PaymentAttemptId: remote.PaymentAttemptID,
			ProviderEvidenceReference: uuid.NewString(),
			Amount:                    &commonpb.Money{AmountMinor: int64(remote.AcceptedSnapshot.AmountMinor), Currency: string(plan.Currency)},
			ObservedAt:                timestamppb.New(observedAt),
			PostingOutcome:            pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSAL_PENDING,
		}},
	}
	if remote.PostedAt != nil {
		response.PostedAt = timestamppb.New(*remote.PostedAt)
	}

	for _, allocation := range remote.PostedAllocations {
		response.PostedAllocations = append(response.PostedAllocations, &pb.CollectionPostedAllocation{
			ItemId: allocation.ItemID.String(), ComponentId: allocation.ComponentID.String(),
			AllocationId: allocation.AllocationID.String(), PostingReference: allocation.PostingReference,
			Amount: &commonpb.Money{AmountMinor: int64(allocation.AmountMinor), Currency: string(plan.Currency)},
		})
	}

	return response
}

// TestE2E_CollectionPostedReversalEvidence exercises real HTTP Prepare/Start,
// the normal isolated FC simulator posting, and the actual generated Get RPC
// adapter with wire-level reversal evidence. The v1 contract explicitly
// preserves original posting facts when reporting a bank reversal. This test
// asserts BNPL can consume such an observation, not that live FC emits it or
// has a dedicated reversal notification.
func TestE2E_CollectionPostedReversalEvidence(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	var principal, before, remainingBefore uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(
		fx.ctx,
		`SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor,c.remaining_principal_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`,
		fx.contractID,
	).Scan(&installment, &principal, &account, &before, &remainingBefore))
	require.Positive(t, principal)
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	created := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method: http.MethodPost, path: base, headers: auth,
		body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted,
	})
	var decoded struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &decoded))
	batchID := decoded.Data.ID
	require.NotEqual(t, uuid.Nil, batchID)
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method: http.MethodPost, path: base + "/" + batchID.String() + "/start", headers: auth, status: http.StatusAccepted,
	})
	var raw []byte
	var collectionID, key string
	require.NoError(t, fx.db.QueryRow(
		fx.ctx,
		"SELECT snapshot,financial_collection_payment_id,idempotency_key FROM bnpl.repayment_batches WHERE id=$1",
		batchID,
	).Scan(&raw, &collectionID, &key))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(raw, &plan))
	require.NoError(t, plan.Validate())
	require.Equal(t, principal, plan.TotalMinor, "fixture is a principal-only installment")
	require.NoError(t, fx.fc.SetCollectionOutcome(collectionID, extcollection.Succeeded))
	remote, err := fx.fc.GetBySource(fx.ctx, batchID)
	require.NoError(t, err)
	require.True(t, remote.IsAuthoritativelySettled())
	require.NotNil(t, remote.AcceptedSnapshot)
	require.Equal(t, plan.TotalMinor, remote.AcceptedSnapshot.AmountMinor)
	require.NotNil(t, remote.PostedAt)
	require.NotNil(t, remote.ProviderPaidAt)
	require.NotEmpty(t, remote.PostedAllocations)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, batchID)
	require.NoError(t, err)

	var originalEvidence []byte
	var originalSettlementID uuid.UUID
	require.NoError(t, fx.db.QueryRow(
		fx.ctx,
		"SELECT id,posting_evidence FROM bnpl.repayment_batch_settlements WHERE batch_id=$1",
		batchID,
	).Scan(&originalSettlementID, &originalEvidence))
	assertUnchangedAccounting := func(t *testing.T) {
		t.Helper()
		var settlementID uuid.UUID
		var evidence []byte
		var status model.RepaymentBatchStatus
		var installmentStatus model.InstallmentStatus
		var settlements, allocations, liveClaims, effects, legacyAttempts int
		var exposure, remaining uint64
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.repayment_batches WHERE id=$1", batchID).Scan(&status))
		require.Equal(t, model.PostedRepaymentBatchStatus, status)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT status FROM bnpl.installments WHERE id=$1", installment).Scan(&installmentStatus))
		require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT id,posting_evidence FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", batchID).Scan(&settlementID, &evidence))
		require.Equal(t, originalSettlementID, settlementID)
		require.Equal(t, originalEvidence, evidence)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", batchID).Scan(&settlements))
		require.Equal(t, 1, settlements)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations WHERE settlement_id=$1", settlementID).Scan(&allocations))
		require.Equal(t, 1, allocations)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", batchID).Scan(&liveClaims))
		require.Zero(t, liveClaims)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id=$2", account, installment).Scan(&effects))
		require.Equal(t, 1, effects)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
		require.Equal(t, before-principal, exposure)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT remaining_principal_amount_minor FROM bnpl.contracts WHERE id=$1", fx.contractID).Scan(&remaining))
		require.Equal(t, remainingBefore-principal, remaining)
		require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE installment_id=$1 AND purpose='installment_repayment'", installment).Scan(&legacyAttempts))
		require.Zero(t, legacyAttempts)
	}
	assertUnchangedAccounting(t)

	reversalID := uuid.NewString()
	response := canonicalReversalResponse(t, plan, remote, key, reversalID)
	localServer := connectReversalObservationServer(t, fx, response)
	ctx := trace.WithCorrelationID(fx.ctx, uuid.NewString())
	result, err := fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, extcollection.BankReversed, result.Status)
	require.Equal(t, extcollection.ProviderReversed, result.ProviderOutcome)
	require.Equal(t, extcollection.ReversalPending, result.PostingOutcome)
	require.False(t, result.IsAuthoritativelySettled())
	payload, err := json.Marshal(result)
	require.NoError(t, err)
	assert.Contains(t, string(payload), reversalID, "actual gRPC mapper must retain contractual FC reversal identity")
	var revision int64
	var incident *string
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT last_aggregate_revision,last_reason_code FROM bnpl.repayment_batches WHERE id=$1", batchID).Scan(&revision, &incident))
	require.Equal(t, remote.AggregateRevision+1, revision)
	assert.NotNil(t, incident, "a valid reversal must record a durable incident independently of original Posted status")
	assertUnchangedAccounting(t)

	// An ordinary delayed accounting notification is a wake-up to the same
	// canonical Get; there is no new or fabricated FC reversal-event type.
	// The simulator does not expose journal locator identity: as with existing
	// accounted-event fixtures, only that non-authoritative locator is synthetic.
	const topic = "isolated-posted-collection-reversal"
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = topic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = topic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	notification, err := json.Marshal(map[string]any{
		"snapshot_id": collectionID, "snapshot_revision": remote.SnapshotRevision,
		"payment_intent_id": remote.PaymentIntentID, "payment_attempt_id": remote.PaymentAttemptID,
		"journal_entry_id": uuid.NewString(), "amount_minor": remote.AcceptedSnapshot.AmountMinor, "currency": string(plan.Currency),
	})
	require.NoError(t, err)
	msg := messaging.Message{
		Topic:   fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents,
		Value:   notification,
		Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)},
	}
	assert.NoError(t, registry.Handle(ctx, msg), "a validated delayed accounted wake-up must retain the reversal instead of ignoring it")
	assert.NoError(t, registry.Handle(ctx, msg), "replay must not duplicate an incident or accounting")
	var inboxStatus string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, string(msg.Headers["x-event-id"])).Scan(&inboxStatus))
	require.Equal(t, "processed", inboxStatus)
	assertUnchangedAccounting(t)

	var badEvent map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(notification, &badEvent))
	badEvent["payment_attempt_id"], err = json.Marshal(uuid.NewString())
	require.NoError(t, err)
	badMessage := msg
	badMessage.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	badMessage.Value, err = json.Marshal(badEvent)
	require.NoError(t, err)
	err = registry.Handle(ctx, badMessage)
	require.Error(t, err, "unrelated notification must not acknowledge as success")
	require.True(t, messaging.IsNonRetryable(err))

	assertHistory := func(wantRows, wantIDs int, wantRevision int64, wantReason string) {
		t.Helper()
		var rows, ids int
		var observedRevision int64
		var reason string
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*),count(DISTINCT reversal_id) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batchID).Scan(&rows, &ids))
		require.Equal(t, wantRows, rows)
		require.Equal(t, wantIDs, ids)
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT last_aggregate_revision,last_reason_code FROM bnpl.repayment_batches WHERE id=$1`, batchID).Scan(&observedRevision, &reason))
		require.Equal(t, wantRevision, observedRevision)
		require.Equal(t, wantReason, reason)
		assertUnchangedAccounting(t)
	}
	const pendingReview = "collection_reversal_pending_review"
	const evidenceConflict = "collection_reversal_evidence_conflict"
	assertHistory(2, 1, response.AggregateRevision, pendingReview)
	var retainedEvidence []byte
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT evidence FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1 AND reversal_id=$2 AND aggregate_revision=$3`, batchID, reversalID, response.AggregateRevision).Scan(&retainedEvidence))
	require.Contains(t, string(retainedEvidence), response.BankReversals[0].ProviderEvidenceReference)
	var updateAllowed, deleteAllowed bool
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT has_table_privilege('bnpl','bnpl.repayment_batch_reversal_observations','UPDATE'),has_table_privilege('bnpl','bnpl.repayment_batch_reversal_observations','DELETE')`).Scan(&updateAllowed, &deleteAllowed))
	require.False(t, updateAllowed)
	require.False(t, deleteAllowed)

	// A real deferred constraint failure at COMMIT rolls back the observation
	// history and revision together, before retry from a fresh application pool.
	second := proto.Clone(response).(*pb.CollectionPaymentStatusResponse)
	second.AggregateRevision++
	second.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSED
	second.BankReversals[0].PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSED
	localServer.response.Store(second)
	_, err = fx.db.Exec(ctx, `CREATE FUNCTION bnpl.test_collection_reversal_commit_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'TEST_COLLECTION_REVERSAL_COMMIT_FAULT' USING ERRCODE='40001'; END; $$; CREATE CONSTRAINT TRIGGER test_collection_reversal_commit_fault AFTER INSERT ON bnpl.repayment_batch_reversal_observations DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION bnpl.test_collection_reversal_commit_fault()`)
	require.NoError(t, err)
	removed := false
	removeFault := func() {
		if removed {
			return
		}

		removed = true
		_, err := fx.db.Exec(context.Background(), `DROP TRIGGER test_collection_reversal_commit_fault ON bnpl.repayment_batch_reversal_observations; DROP FUNCTION bnpl.test_collection_reversal_commit_fault()`)
		require.NoError(t, err)
	}
	t.Cleanup(removeFault)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	assertHistory(2, 1, response.AggregateRevision, pendingReview)
	removeFault()

	oldPool, ok := fx.app.Pool.(*postgres.Pool)
	require.True(t, ok, "fixture uses the production concrete pool")
	fresh, err := postgres.NewPool(ctx, oldPool.Pool.Config().Copy())
	require.NoError(t, err)
	oldUseCases := fx.app.UseCases
	fx.app.Pool = fresh
	t.Cleanup(func() {
		fx.app.Pool = oldPool
		fx.app.UseCases = oldUseCases
		require.NoError(t, fresh.Close())
	})
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertHistory(4, 1, second.AggregateRevision, pendingReview)

	// Two independent workers both receive an identical wire observation at a
	// controlled barrier. One insertion wins; exact replay is an idempotent no-op.
	third := proto.Clone(second).(*pb.CollectionPaymentStatusResponse)
	third.AggregateRevision++
	localServer.response.Store(third)
	localServer.blocked.Store(true)
	workerCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	workers := make(chan error, 2)
	for _, reconcile := range []func(context.Context, uuid.UUID) (extcollection.Result, error){oldUseCases.RepaymentBatch.Reconcile, fx.app.UseCases.RepaymentBatch.Reconcile} {
		go func() {
			_, err := reconcile(workerCtx, batchID)
			workers <- err
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-localServer.ready:
		case <-workerCtx.Done():
			t.Fatal("both workers must reach the actual Get barrier")
		}
	}
	localServer.blocked.Store(false)
	close(localServer.proceed)
	for i := 0; i < 2; i++ {
		select {
		case err := <-workers:
			require.NoError(t, err)
		case <-workerCtx.Done():
			t.Fatal("both reconciliation workers must complete")
		}
	}
	assertHistory(6, 1, third.AggregateRevision, pendingReview)

	// Commit-ack loss is injected only AFTER an independent connection proves
	// the actual reversal row was committed. Recovery cannot insert it twice.
	fourth := proto.Clone(third).(*pb.CollectionPaymentStatusResponse)
	fourth.AggregateRevision++
	localServer.response.Store(fourth)
	observer := independentCommitObserver(t, fx.db)
	faultPool := &checkoutCommitFaultPool{Pool: fresh, observe: func() bool {
		var count int
		err := observer.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1 AND aggregate_revision=$2`, batchID, fourth.AggregateRevision).Scan(&count)
		return err == nil && count == 2
	}}
	fx.app.Pool = faultPool
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	faultRegistry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	recoveryMessage := msg
	recoveryMessage.Headers = map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}
	err = faultRegistry.Handle(ctx, recoveryMessage)
	require.ErrorIs(t, err, errCheckoutCommitLost)
	require.Equal(t, 1, faultPool.lost)
	assertHistory(8, 1, fourth.AggregateRevision, pendingReview)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, string(recoveryMessage.Headers["x-event-id"])).Scan(&inboxStatus))
	require.Equal(t, "received", inboxStatus)
	fx.app.Pool = fresh
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	registry, err = fx.app.RegisterConsumers()
	require.NoError(t, err)
	require.NoError(t, registry.Handle(ctx, recoveryMessage))
	require.NoError(t, registry.Handle(ctx, recoveryMessage))
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.integration_inbox WHERE source_service='financial-core' AND event_id=$1`, string(recoveryMessage.Headers["x-event-id"])).Scan(&inboxStatus))
	require.Equal(t, "processed", inboxStatus)
	assertHistory(8, 1, fourth.AggregateRevision, pendingReview)

	// An older, authenticated observation can carry a previously unseen
	// reversal identity. Preserve it without lowering the aggregate revision.
	late := proto.Clone(response).(*pb.CollectionPaymentStatusResponse)
	late.BankReversals[0].ReversalId = uuid.NewString()
	late.BankReversals[0].ProviderEvidenceReference = uuid.NewString()
	localServer.response.Store(late)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	assertHistory(9, 2, fourth.AggregateRevision, pendingReview)

	// Same reversal ID with conflicting immutable money is distinct evidence,
	// not a new incident or a reason to rewrite the original reversal.
	changed := proto.Clone(fourth).(*pb.CollectionPaymentStatusResponse)
	changed.BankReversals[0].Amount.AmountMinor++
	localServer.response.Store(changed)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	assertHistory(10, 2, fourth.AggregateRevision, evidenceConflict)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	assertHistory(10, 2, fourth.AggregateRevision, evidenceConflict)

	// Status-only reversal reports and later contradictory original posting
	// references must be retained without assigning an invented reversal ID.
	statusOnly := proto.Clone(fourth).(*pb.CollectionPaymentStatusResponse)
	statusOnly.AggregateRevision++
	statusOnly.BankReversals = nil
	localServer.response.Store(statusOnly)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertHistory(11, 2, statusOnly.AggregateRevision, evidenceConflict)
	badPosting := proto.Clone(statusOnly).(*pb.CollectionPaymentStatusResponse)
	badPosting.AggregateRevision++
	badPosting.PostedAllocations[0].PostingReference = "conflicting-original-posting"
	localServer.response.Store(badPosting)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	assertHistory(12, 2, badPosting.AggregateRevision, evidenceConflict)

	// Ordinary UNKNOWN and timeouts after local posting are not reversals and
	// cannot clear the existing incident. Later clean original success doesn't
	// rewrite or reapply it either.
	unknown := proto.Clone(statusOnly).(*pb.CollectionPaymentStatusResponse)
	unknown.AggregateRevision = badPosting.AggregateRevision + 1
	unknown.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_RECONCILIATION_REQUIRED
	unknown.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_UNKNOWN
	unknown.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_PENDING
	localServer.response.Store(unknown)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertHistory(12, 2, unknown.AggregateRevision, evidenceConflict)
	localServer.unavailable.Store(true)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err)
	assertHistory(12, 2, unknown.AggregateRevision, evidenceConflict)
	localServer.unavailable.Store(false)
	clean := proto.Clone(statusOnly).(*pb.CollectionPaymentStatusResponse)
	clean.AggregateRevision = unknown.AggregateRevision + 1
	clean.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED
	clean.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED
	clean.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED
	localServer.response.Store(clean)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertHistory(12, 2, clean.AggregateRevision, evidenceConflict)
	var originalRetained []byte
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT evidence FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1 AND reversal_id=$2 AND aggregate_revision=$3`, batchID, reversalID, response.AggregateRevision).Scan(&originalRetained))
	require.Equal(t, retainedEvidence, originalRetained)
	require.Zero(t, localServer.unexpectedCommands.Load())
}

// Provider reversal before FC accounting is complete retains original claims.
// A later genuinely newer clean authoritative posting can settle exactly once,
// while a contradictory same-revision status cannot authorize the local effect.
func TestE2E_CollectionReversalBeforePosting(t *testing.T) {
	fx := activateCollectionPurchase(t)
	ctx := trace.WithCorrelationID(fx.ctx, uuid.NewString())
	var previousObservations int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations`).Scan(&previousObservations))
	require.Zero(t, previousObservations, "isolated fixture reset must remove reversal observations from earlier scenarios")
	var installment model.InstallmentID
	var account model.CreditAccountID
	var principal, before uint64
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	created := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method: http.MethodPost, path: base, headers: auth,
		body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusAccepted,
	})
	var decoded struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &decoded))
	batchID := decoded.Data.ID
	require.NotEqual(t, uuid.Nil, batchID)
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method: http.MethodPost, path: base + "/" + batchID.String() + "/start", headers: auth, status: http.StatusAccepted,
	})
	var raw []byte
	var collectionID, key string
	require.NoError(t, fx.db.QueryRow(ctx, "SELECT snapshot,financial_collection_payment_id,idempotency_key FROM bnpl.repayment_batches WHERE id=$1", batchID).Scan(&raw, &collectionID, &key))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(raw, &plan))
	require.EqualValues(t, principal, plan.TotalMinor)
	require.NoError(t, fx.fc.SetCollectionOutcome(collectionID, extcollection.AccountingPending))
	remote, err := fx.fc.GetBySource(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, extcollection.AccountingPending, remote.Status)
	require.Nil(t, remote.PostedAt)
	require.Empty(t, remote.PostedAllocations)
	response := canonicalReversalResponse(t, plan, remote, key, uuid.NewString())
	localServer := connectReversalObservationServer(t, fx, response)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)

	assertState := func(posted bool, expectedRevision int64, expectedHistory int) {
		t.Helper()
		var activeClaims, postedRows, effects, historyRows int
		var exposure uint64
		var batchStatus model.RepaymentBatchStatus
		var installmentStatus model.InstallmentStatus
		var reason string
		var revision int64
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT status,last_reason_code,last_aggregate_revision FROM bnpl.repayment_batches WHERE id=$1`, batchID).Scan(&batchStatus, &reason, &revision))
		require.Equal(t, expectedRevision, revision)
		require.Equal(t, "collection_reversal_pending_review", reason)
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_reversal_observations WHERE batch_id=$1`, batchID).Scan(&historyRows))
		require.Equal(t, expectedHistory, historyRows)
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, batchID).Scan(&activeClaims))
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, batchID).Scan(&postedRows))
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, installment).Scan(&installmentStatus))
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id=$2`, account, installment).Scan(&effects))
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
		if posted {
			require.Equal(t, model.PostedRepaymentBatchStatus, batchStatus)
			require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
			require.Zero(t, activeClaims)
			require.Equal(t, 1, postedRows)
			require.Equal(t, 1, effects)
			require.Equal(t, before-principal, exposure)
		} else {
			require.Equal(t, model.ManualReviewRepaymentBatchStatus, batchStatus)
			require.NotEqual(t, model.PaidInstallmentStatus, installmentStatus)
			require.Equal(t, 1, activeClaims)
			require.Zero(t, postedRows)
			require.Zero(t, effects)
			require.Equal(t, before, exposure)
		}
	}
	assertState(false, response.AggregateRevision, 2)

	// The isolated FC simulator now produces actual accounting evidence for
	// the very same frozen snapshot; the wire fixture controls only ordering.
	require.NoError(t, fx.fc.SetCollectionOutcome(collectionID, extcollection.Succeeded))
	posted, err := fx.fc.GetBySource(ctx, batchID)
	require.NoError(t, err)
	require.True(t, posted.IsAuthoritativelySettled())
	clean := canonicalReversalResponse(t, plan, posted, key, response.BankReversals[0].ReversalId)
	clean.BankReversals = nil
	clean.AggregateRevision = response.AggregateRevision
	clean.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED
	clean.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED
	clean.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED
	localServer.response.Store(clean)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.Error(t, err, "same-revision conflicting success cannot authorize local posting")
	assertState(false, response.AggregateRevision, 2)

	// Older clean posting is captured before the subsequent reversal is observed
	// by another independent pool. Even though the old result is financially
	// well formed, its finally observed revision must not release the claim.
	oldPool, ok := fx.app.Pool.(*postgres.Pool)
	require.True(t, ok)
	originalUseCases := fx.app.UseCases
	otherPool, err := postgres.NewPool(ctx, oldPool.Pool.Config().Copy())
	require.NoError(t, err)
	fx.app.Pool = otherPool
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)
	t.Cleanup(func() {
		fx.app.Pool = oldPool
		fx.app.UseCases = originalUseCases
		require.NoError(t, otherPool.Close())
	})
	older := proto.Clone(clean).(*pb.CollectionPaymentStatusResponse)
	older.AggregateRevision++
	laterReversal := proto.Clone(response).(*pb.CollectionPaymentStatusResponse)
	laterReversal.AggregateRevision = older.AggregateRevision + 1
	localServer.response.Store(older)
	localServer.blocked.Store(true)
	workerCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	completed := make(chan error, 1)
	go func() {
		_, err := originalUseCases.RepaymentBatch.Reconcile(workerCtx, batchID)
		completed <- err
	}()
	select {
	case <-localServer.ready:
	case <-workerCtx.Done():
		t.Fatal("older posting must reach Get barrier")
	}
	localServer.response.Store(laterReversal)
	localServer.blocked.Store(false)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(workerCtx, batchID)
	require.NoError(t, err)
	assertState(false, laterReversal.AggregateRevision, 4)
	close(localServer.proceed)
	select {
	case err := <-completed:
		require.Error(t, err)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	case <-workerCtx.Done():
		t.Fatal("older posting failed to resume")
	}
	assertState(false, laterReversal.AggregateRevision, 4)

	newer := proto.Clone(clean).(*pb.CollectionPaymentStatusResponse)
	newer.AggregateRevision = laterReversal.AggregateRevision + 1
	localServer.response.Store(newer)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertState(true, newer.AggregateRevision, 4)
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(ctx, batchID)
	require.NoError(t, err)
	assertState(true, newer.AggregateRevision, 4)
	require.Zero(t, localServer.unexpectedCommands.Load())
}
