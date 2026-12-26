package grpc

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

type testPayoutStatusServer struct {
	businesssettlementv1.UnimplementedSettlementPayoutStatusServiceServer
	onStatus func(*businesssettlementv1.GetSettlementPayoutStatusRequest) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error)
}

func (s testPayoutStatusServer) GetSettlementPayoutStatus(
	_ context.Context,
	req *businesssettlementv1.GetSettlementPayoutStatusRequest,
) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error) {
	return s.onStatus(req)
}

func TestSettlementPayoutStatusOfficialWire(t *testing.T) {
	payout, allocation, attempt := uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 12, 21, 12, 0, 0, 123456789, time.UTC)
	attemptString := attempt.String()
	statuses := []extmerchantsettlement.PayoutStatus{
		extmerchantsettlement.PayoutRequested, extmerchantsettlement.PayoutProcessing, extmerchantsettlement.PayoutUnknown,
		extmerchantsettlement.PayoutSucceeded, extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed,
	}

	for i, expected := range statuses {
		t.Run(string(expected), func(t *testing.T) {
			client := newPayoutStatusTestClient(t, testPayoutStatusServer{
				onStatus: func(req *businesssettlementv1.GetSettlementPayoutStatusRequest) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error) {
					if req.GetPayoutId() != payout.String() {
						return nil, status.Error(codes.InvalidArgument, "unexpected identity")
					}

					return &businesssettlementv1.GetSettlementPayoutStatusResponse{
						PayoutId: payout.String(), AllocationId: allocation.String(), PayoutAttemptId: &attemptString,
						Status: businesssettlementv1.SettlementPayoutStatus(i + 1), StatusChangedAt: timestamppb.New(at),
					}, nil
				},
			})
			got, err := client.GetSettlementPayoutStatus(withTestCorrelation(t.Context()), payout)
			require.NoError(t, err)
			require.Equal(t, extmerchantsettlement.PayoutStatusObservation{
				PayoutID: payout, AllocationID: allocation, AttemptID: &attempt, Status: expected, ChangedAt: &at,
			}, got)
		})
	}

	t.Run("absent attempt and source timestamp remain absent", func(t *testing.T) {
		client := newPayoutStatusTestClient(t, testPayoutStatusServer{
			onStatus: func(*businesssettlementv1.GetSettlementPayoutStatusRequest) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error) {
				return &businesssettlementv1.GetSettlementPayoutStatusResponse{
					PayoutId: payout.String(), AllocationId: allocation.String(),
					Status: businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_PROCESSING,
				}, nil
			},
		})
		got, err := client.GetSettlementPayoutStatus(withTestCorrelation(t.Context()), payout)
		require.NoError(t, err)
		require.Nil(t, got.AttemptID)
		require.Nil(t, got.ChangedAt)
	})

	for _, tc := range []struct {
		name   string
		mutate func(*businesssettlementv1.GetSettlementPayoutStatusResponse)
	}{
		{name: "unknown enum", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) { r.Status = 99 }},
		{name: "unspecified", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) { r.Status = 0 }},
		{name: "wrong payout", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) { r.PayoutId = uuid.NewString() }},
		{name: "zero allocation", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) { r.AllocationId = uuid.Nil.String() }},
		{name: "malformed attempt", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) {
			bad := "x" + attempt.String() + "y"
			r.PayoutAttemptId = &bad
		}},
		{name: "invalid timestamp", mutate: func(r *businesssettlementv1.GetSettlementPayoutStatusResponse) {
			r.StatusChangedAt = &timestamppb.Timestamp{Nanos: 1000000000}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newPayoutStatusTestClient(t, testPayoutStatusServer{
				onStatus: func(*businesssettlementv1.GetSettlementPayoutStatusRequest) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error) {
					reply := &businesssettlementv1.GetSettlementPayoutStatusResponse{
						PayoutId: payout.String(), AllocationId: allocation.String(),
						Status: businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_SUCCEEDED, StatusChangedAt: timestamppb.New(at),
					}
					tc.mutate(reply)
					return reply, nil
				},
			})
			_, err := client.GetSettlementPayoutStatus(withTestCorrelation(t.Context()), payout)
			require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
		})
	}

	for _, code := range []codes.Code{codes.NotFound, codes.PermissionDenied, codes.Unavailable, codes.DeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			client := newPayoutStatusTestClient(t, testPayoutStatusServer{
				onStatus: func(*businesssettlementv1.GetSettlementPayoutStatusRequest) (*businesssettlementv1.GetSettlementPayoutStatusResponse, error) {
					return nil, status.Error(code, "test failure")
				},
			})
			got, err := client.GetSettlementPayoutStatus(withTestCorrelation(t.Context()), payout)
			require.Error(t, err)
			require.False(t, got.IsValid())
		})
	}
}

func newPayoutStatusTestClient(t *testing.T, handler testPayoutStatusServer) *Client {
	t.Helper()
	listener := bufconn.Listen(bufconnSize)
	server := grpc.NewServer()
	businesssettlementv1.RegisterSettlementPayoutStatusServiceServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
	})

	conn, err := grpc.NewClient(
		"passthrough:///settlement-payout-status-test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client, err := New(conn, time.Second, cbnoop.New(), lognoop.New(), "")
	require.NoError(t, err)

	return client
}
