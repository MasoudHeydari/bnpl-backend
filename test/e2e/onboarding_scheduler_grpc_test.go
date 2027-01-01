//go:build development && e2e

package e2e_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	pb "github.com/parstis/bnpl-backend/gen/proto/financial/payoutdestination/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	taskinprocess "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/inprocess"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/task"
)

type scheduledOnboardingReadinessServer struct {
	pb.UnimplementedMerchantSettlementReadinessServiceServer
	merchant model.ExternalMerchantID
	read     func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
	observed chan string
}

func (s *scheduledOnboardingReadinessServer) GetMerchantSettlementReadiness(
	ctx context.Context,
	request *pb.GetMerchantSettlementReadinessRequest,
) (*pb.GetMerchantSettlementReadinessResponse, error) {
	correlations := metadata.ValueFromIncomingContext(ctx, "x-correlation-id")
	if len(correlations) != 1 || strings.TrimSpace(correlations[0]) == "" {
		return nil, status.Error(codes.InvalidArgument, "required correlation metadata is absent or ambiguous")
	}
	if request.GetMerchantId() != s.merchant.String() {
		return nil, status.Error(codes.InvalidArgument, "wrong merchant")
	}
	ref, err := s.read(ctx, s.merchant)
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	select {
	case s.observed <- correlations[0]:
	default:
	}
	return &pb.GetMerchantSettlementReadinessResponse{
		Result: &pb.GetMerchantSettlementReadinessResponse_Ready_{
			Ready: &pb.GetMerchantSettlementReadinessResponse_Ready{
				DestinationId:      ref.ID.String(),
				DestinationVersion: ref.Version,
			},
		},
		ObservedAt: timestamppb.New(ref.ObservedAt),
	}, nil
}

// Only the worker's readiness RPC is routed over gRPC; all other FC surfaces
// remain on the fixture's existing simulator and observation wrapper.
type scheduledOnboardingReadinessClient struct {
	*pointConfirmationRPCObserver
	readiness *checkoutgrpc.Client
}

func (c *scheduledOnboardingReadinessClient) ReadSettlementDestination(
	ctx context.Context,
	merchant model.ExternalMerchantID,
) (model.SettlementDestinationReference, error) {
	return c.readiness.ReadSettlementDestination(ctx, merchant)
}

func assertScheduledOnboardingReadiness(
	t *testing.T,
	ctx context.Context,
	app *bootstrap.App,
	db *pgxpool.Pool,
	observer *pointConfirmationRPCObserver,
	merchant model.ExternalMerchantID,
	point model.MerchantAcceptancePointID,
	annex model.AgreementID,
) {
	t.Helper()
	localServer := &scheduledOnboardingReadinessServer{
		merchant: merchant,
		read:     observer.ReadSettlementDestination,
		observed: make(chan string, 8),
	}
	listener := bufconn.Listen(1024 * 1024)
	server := grpcclient.NewServer()
	pb.RegisterMerchantSettlementReadinessServiceServer(server, localServer)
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
		"passthrough:///scheduler-readiness-local",
		grpcclient.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpcclient.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })

	readiness, err := checkoutgrpc.New(
		conn,
		2*time.Second,
		app.Infrastructure.CircuitBreaker,
		app.Infrastructure.Logger,
		"sandbox_payment",
	)
	require.NoError(t, err)
	app.External.CheckoutPaymentClient = &scheduledOnboardingReadinessClient{
		pointConfirmationRPCObserver: observer,
		readiness:                    readiness,
	}
	app.UseCases, err = app.NewUseCases()
	require.NoError(t, err)

	// The accepted Annex already exists in the isolated database, issued and
	// signed by the exact existing HTTP fixture. Don't call Advance again.
	app.Config.Infrastructure.Task.Scheduled = config.ScheduledTasks{
		MerchantOnboardingContinuation: config.TaskDefinition{
			Enabled: true,
			Handler: "merchant_onboarding_continuation",
			Trigger: config.TaskTrigger{
				Type:       task.TriggerInterval,
				Interval:   "1h",
				RunOnStart: true,
			},
		},
	}
	logger := &metadataTaskCompletionLogger{
		Logger:    app.Infrastructure.Logger,
		completed: make(chan struct{}, 4),
	}
	runtime, err := taskinprocess.New(taskinprocess.Config{}, logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	app.Infrastructure.Task = runtime
	require.NoError(t, app.RegisterTasks())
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
		t.Fatal("scheduled accepted-Annex continuation did not reach readiness gRPC; missing correlation fails before transport on original code")
	}
	awaitMetadataTaskCompletion(t, logger.completed)
	assertExactlyOneActivePoint := func() {
		t.Helper()
		var pointStatus model.MerchantAcceptancePointStatus
		var activationEvents, links, acceptedContinuations int
		require.NoError(t, db.QueryRow(ctx, `SELECT COALESCE(
			(SELECT to_status FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 ORDER BY revision DESC LIMIT 1),
			(SELECT status FROM bnpl.merchant_acceptance_points WHERE id=$1))`, point).Scan(&pointStatus))
		require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'`, point).Scan(&activationEvents))
		require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1`, point).Scan(&links))
		require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations q JOIN bnpl.merchant_onboarding_consents c ON c.command_id=q.consent_command_id WHERE c.agreement_id=$1 AND q.completed_at IS NOT NULL`, annex).Scan(&acceptedContinuations))
		require.Equal(t, model.ActiveAcceptancePointStatus, pointStatus)
		require.Equal(t, 1, activationEvents)
		require.Zero(t, links)
		require.Equal(t, 1, acceptedContinuations, "the exact accepted Annex continuation completed")
	}
	assertExactlyOneActivePoint()
	require.NoError(t, runtime.Dispatch(context.Background(), task.Command{Handler: "merchant_onboarding_continuation"}))
	awaitMetadataTaskCompletion(t, logger.completed)
	assertExactlyOneActivePoint()
}
