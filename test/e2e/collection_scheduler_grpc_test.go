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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	taskinprocess "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/inprocess"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/task"
)

// A completion observer on the runtime's ordinary log checkpoint allows the
// test to wait for complete jobs without replacing the registered task.
type metadataTaskCompletionLogger struct {
	corelog.Logger
	completed chan struct{}
}

func (l *metadataTaskCompletionLogger) With(args ...any) corelog.Logger {
	return &metadataTaskCompletionLogger{Logger: l.Logger.With(args...), completed: l.completed}
}
func (l *metadataTaskCompletionLogger) WithContext(ctx context.Context) corelog.Logger {
	return &metadataTaskCompletionLogger{Logger: l.Logger.WithContext(ctx), completed: l.completed}
}
func (l *metadataTaskCompletionLogger) Info(event corelog.Event, fields ...corelog.Field) {
	l.Logger.Info(event, fields...)
	if event.Message() == "task execution completed" {
		select {
		case l.completed <- struct{}{}:
		default:
		}
	}
}
func awaitMetadataTaskCompletion(t *testing.T, completed <-chan struct{}) {
	t.Helper()
	select {
	case <-completed:
	case <-time.After(5 * time.Second):
		t.Fatal("registered worker did not complete")
	}
}

type schedulerCollectionServer struct {
	pb.UnimplementedCollectionPaymentServiceServer
	response *pb.CollectionPaymentStatusResponse
	observed chan string
}

func (s *schedulerCollectionServer) GetCollectionPayment(
	ctx context.Context,
	request *pb.GetCollectionPaymentRequest,
) (*pb.CollectionPaymentStatusResponse, error) {
	correlations := metadata.ValueFromIncomingContext(ctx, "x-correlation-id")
	if len(correlations) != 1 || strings.TrimSpace(correlations[0]) == "" {
		return nil, status.Error(codes.InvalidArgument, "required correlation metadata is absent or ambiguous")
	}
	if request.GetCollectionPaymentId() != s.response.GetSnapshot().GetCollectionPaymentId() {
		return nil, status.Error(codes.InvalidArgument, "wrong collection identity")
	}
	select {
	case s.observed <- correlations[0]:
	default:
	}
	return s.response, nil
}

// Use legitimate HTTP fixture commands to reserve a collection and start a
// sandbox payment, then run actual Bootstrap Registry + scheduler + generated
// FC gRPC adapter against an isolated read-only FC server. The remote receipt
// is derived from the existing simulator, not invented by the test.
func TestE2E_CollectionScheduledReconciliationWithGRPCMetadata(t *testing.T) {
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(
		fx.ctx,
		"SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1",
		fx.contractID,
	).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	auth[header.IdempotencyKey] = uuid.NewString()
	const base = "/api/v1/repayment-batches"
	created := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method:  http.MethodPost,
		path:    base,
		headers: auth,
		body:    fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()),
		status:  http.StatusAccepted,
	})
	var decoded struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &decoded))
	require.NotEqual(t, uuid.Nil, decoded.Data.ID)
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{
		method:  http.MethodPost,
		path:    base + "/" + decoded.Data.ID.String() + "/start",
		headers: auth,
		status:  http.StatusAccepted,
	})
	var raw []byte
	var collectionID, key string
	var revisionBefore int64
	require.NoError(t, fx.db.QueryRow(
		fx.ctx,
		"SELECT snapshot, financial_collection_payment_id, idempotency_key, last_aggregate_revision FROM bnpl.repayment_batches WHERE id=$1",
		decoded.Data.ID,
	).Scan(&raw, &collectionID, &key, &revisionBefore))
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(raw, &plan))
	require.NoError(t, fx.fc.SetCollectionOutcome(collectionID, extcollection.Succeeded))
	remote, err := fx.fc.GetBySource(fx.ctx, decoded.Data.ID)
	require.NoError(t, err)
	require.NotNil(t, remote.AcceptedSnapshot)
	require.Equal(t, extcollection.Succeeded, remote.Status)
	require.Greater(t, remote.AggregateRevision, revisionBefore)
	require.True(t, remote.IsAuthoritativelySettled())
	require.NotNil(t, remote.PostedAt)
	require.NotEmpty(t, remote.PostedAllocations)
	wire, err := collectiongrpc.WirePlan(plan, key)
	require.NoError(t, err)

	localServer := &schedulerCollectionServer{
		observed: make(chan string, 1),
		response: &pb.CollectionPaymentStatusResponse{
			Snapshot: &pb.CollectionPaymentSnapshot{
				CollectionPaymentId: collectionID,
				Source:              wire.Source,
				PayerCustomerId:     wire.PayerCustomerId,
				ObligorCustomerId:   wire.ObligorCustomerId,
				Description:         wire.Description,
				Items:               wire.Items,
				PaymentAmount:       wire.PaymentAmount,
				AcceptedAt:          timestamppb.New(remote.AcceptedSnapshot.AcceptedAt),
				ExpiresAt:           timestamppb.New(remote.AcceptedSnapshot.ExpiresAt),
				Revision:            remote.SnapshotRevision,
			},
			Status:            pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED,
			ProviderOutcome:   pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED,
			PostingOutcome:    pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED,
			AggregateRevision: remote.AggregateRevision,
			PaymentIntentId:   &remote.PaymentIntentID,
			PaymentAttemptId:  &remote.PaymentAttemptID,
			PaymentSessionId:  &remote.PaymentSessionID,
		},
	}
	localServer.response.PostedAt = timestamppb.New(*remote.PostedAt)
	if remote.ProviderPaidAt != nil {
		localServer.response.ProviderPaidAt = timestamppb.New(*remote.ProviderPaidAt)
	}
	for _, allocation := range remote.PostedAllocations {
		localServer.response.PostedAllocations = append(localServer.response.PostedAllocations, &pb.CollectionPostedAllocation{
			ItemId:           allocation.ItemID.String(),
			ComponentId:      allocation.ComponentID.String(),
			AllocationId:     allocation.AllocationID.String(),
			Amount:           &commonpb.Money{AmountMinor: int64(allocation.AmountMinor), Currency: string(plan.Currency)},
			PostingReference: allocation.PostingReference,
		})
	}
	// No collection event is published or consumed. The publisher explicitly
	// fails, so successful settlement cannot rely on Kafka.
	fx.app.Infrastructure.Publisher = fakeProviderPaymentPublisher(func(context.Context, string, messaging.Message) error {
		return errors.New("Kafka unavailable during scheduled recovery")
	})
	listener := bufconn.Listen(1024 * 1024)
	server := grpcclient.NewServer()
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
		"passthrough:///scheduler-collection-local",
		grpcclient.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpcclient.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	fx.app.External.CollectionPaymentClient, err = collectiongrpc.New(conn, 2*time.Second, fx.app.Infrastructure.Logger)
	require.NoError(t, err)
	fx.app.UseCases, err = fx.app.NewUseCases()
	require.NoError(t, err)

	// The isolated E2E database already holds the legitimately created batch.
	// Make it scheduler-due without changing any accepted money or outcome.
	_, err = fx.db.Exec(fx.ctx, "UPDATE bnpl.repayment_batches SET next_reconciliation_at=$2 WHERE id=$1", decoded.Data.ID, fx.app.Infrastructure.Clock.Now().Add(-time.Second))
	require.NoError(t, err)

	fx.app.Config.Infrastructure.Task.Scheduled = config.ScheduledTasks{
		RepaymentBatchReconciliation: config.TaskDefinition{
			Enabled: true,
			Handler: "repayment_batch_reconciliation",
			Trigger: config.TaskTrigger{
				Type:       task.TriggerInterval,
				Interval:   "1h",
				RunOnStart: true,
			},
		},
	}
	logger := &metadataTaskCompletionLogger{Logger: fx.app.Infrastructure.Logger, completed: make(chan struct{}, 4)}
	runtime, err := taskinprocess.New(taskinprocess.Config{}, logger, fx.app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	fx.app.Infrastructure.Task = runtime
	require.NoError(t, fx.app.RegisterTasks())
	root, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runtime.Start(root) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("runtime did not stop")
		}
	})
	select {
	case correlation := <-localServer.observed:
		require.NotEmpty(t, correlation)
	case <-time.After(5 * time.Second):
		t.Fatal("registered reconciliation worker did not deliver the FC request; missing correlation fails before transport on the original code")
	}

	require.Eventually(
		t,
		func() bool {
			var aggregate int64
			var state string
			if err := fx.db.QueryRow(fx.ctx, "SELECT last_aggregate_revision, status FROM bnpl.repayment_batches WHERE id=$1", decoded.Data.ID).Scan(&aggregate, &state); err != nil {
				return false
			}
			return aggregate == remote.AggregateRevision && state == "posted"
		},
		5*time.Second,
		25*time.Millisecond,
		"worker must persist FC's authoritative posted observation",
	)

	assertPostedOnce := func() {
		t.Helper()
		var settlements, allocations, effects, claims int
		var exposure uint64
		var installmentStatus model.InstallmentStatus
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1`, decoded.Data.ID).Scan(&settlements))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_settlement_allocations a JOIN bnpl.repayment_batch_settlements s ON s.id=a.settlement_id WHERE s.batch_id=$1 AND a.installment_id=$2`, decoded.Data.ID, installment).Scan(&allocations))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE credit_account_id=$1 AND type='exposure_decreased' AND reference_id=$2`, account, installment).Scan(&effects))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, decoded.Data.ID).Scan(&claims))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, installment).Scan(&installmentStatus))
		require.Equal(t, 1, settlements)
		require.Equal(t, 1, allocations)
		require.Equal(t, 1, effects)
		require.Zero(t, claims)
		require.Equal(t, before-principal, exposure)
		require.Equal(t, model.PaidInstallmentStatus, installmentStatus)
	}
	awaitMetadataTaskCompletion(t, logger.completed)
	assertPostedOnce()
	// Replay from the same registered public scheduler runtime; posted rows
	// should not be claimed again or release exposure a second time.
	require.NoError(t, runtime.Dispatch(context.Background(), task.Command{Handler: "repayment_batch_reconciliation"}))
	awaitMetadataTaskCompletion(t, logger.completed)
	assertPostedOnce()
}
