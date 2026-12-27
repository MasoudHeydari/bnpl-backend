package grpc

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/payoutdestination/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type testSettlementReadinessServer struct {
	payoutdestinationv1.UnimplementedMerchantSettlementReadinessServiceServer
	merchant model.ExternalMerchantID
	response *payoutdestinationv1.GetMerchantSettlementReadinessResponse
	problem  error
}

func (s testSettlementReadinessServer) GetMerchantSettlementReadiness(
	ctx context.Context,
	req *payoutdestinationv1.GetMerchantSettlementReadinessRequest,
) (*payoutdestinationv1.GetMerchantSettlementReadinessResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if req.GetMerchantId() != s.merchant.String() || len(md.Get(correlationMetadataKey)) != 1 || md.Get(correlationMetadataKey)[0] != "corr-test" {
		return nil, status.Error(codes.InvalidArgument, "unexpected merchant or correlation")
	}

	return s.response, s.problem
}

func TestReadSettlementDestinationWireContract(t *testing.T) {
	merchant := model.ExternalMerchantID{1}
	destination := model.ExternalSettlementDestinationID{2}
	observed := time.Date(2026, 12, 20, 20, 52, 41, 123, time.UTC)
	observedAt := timestamppb.New(observed)
	ready := &payoutdestinationv1.GetMerchantSettlementReadinessResponse{
		ObservedAt: observedAt,
		Result: &payoutdestinationv1.GetMerchantSettlementReadinessResponse_Ready_{
			Ready: &payoutdestinationv1.GetMerchantSettlementReadinessResponse_Ready{DestinationId: destination.String(), DestinationVersion: 2},
		},
	}
	notReady := func(reason payoutdestinationv1.GetMerchantSettlementReadinessResponse_Reason) *payoutdestinationv1.GetMerchantSettlementReadinessResponse {
		return &payoutdestinationv1.GetMerchantSettlementReadinessResponse{
			ObservedAt: observedAt,
			Result: &payoutdestinationv1.GetMerchantSettlementReadinessResponse_NotReady_{
				NotReady: &payoutdestinationv1.GetMerchantSettlementReadinessResponse_NotReady{Reason: reason},
			},
		}
	}

	for _, tt := range []struct {
		name     string
		response *payoutdestinationv1.GetMerchantSettlementReadinessResponse
		problem  error
		want     cerr.Code
		notReady bool
	}{
		{name: "ready", response: ready},
		{name: "no verified destination", response: notReady(payoutdestinationv1.GetMerchantSettlementReadinessResponse_NO_VERIFIED_DESTINATION), want: cerr.CodeConflict, notReady: true},
		{name: "ambiguous destination", response: notReady(payoutdestinationv1.GetMerchantSettlementReadinessResponse_AMBIGUOUS_DESTINATION), want: cerr.CodeConflict, notReady: true},
		{name: "malformed response", response: &payoutdestinationv1.GetMerchantSettlementReadinessResponse{ObservedAt: observedAt}, want: cerr.CodeExternalServiceUnavailable},
		{name: "precondition RPC error", problem: status.Error(codes.FailedPrecondition, "not a readiness result"), want: cerr.CodeConflict},
		{name: "aborted RPC error", problem: status.Error(codes.Aborted, "concurrency"), want: cerr.CodeConflict},
		{name: "forbidden", problem: status.Error(codes.PermissionDenied, "denied"), want: cerr.CodeForbidden},
		{name: "unavailable", problem: status.Error(codes.Unavailable, "unavailable"), want: cerr.CodeExternalServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener := bufconn.Listen(bufconnSize)
			server := grpc.NewServer()
			payoutdestinationv1.RegisterMerchantSettlementReadinessServiceServer(
				server,
				testSettlementReadinessServer{merchant: merchant, response: tt.response, problem: tt.problem},
			)
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(func() {
				server.Stop()
				_ = listener.Close()
			})

			conn, err := grpc.NewClient(
				"passthrough:///settlement-readiness-test",
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			client, err := New(conn, time.Second, cbnoop.New(), lognoop.New(), "")
			require.NoError(t, err)

			actual, err := client.ReadSettlementDestination(withTestCorrelation(t.Context()), merchant)
			if tt.want != "" {
				require.True(t, cerr.IsCode(err, tt.want), "%v", err)
				require.Empty(t, actual)
				if tt.notReady {
					require.ErrorIs(t, err, extcheckoutpayment.ErrSettlementDestinationNotReady)
				} else {
					require.NotErrorIs(t, err, extcheckoutpayment.ErrSettlementDestinationNotReady)
				}

				return
			}

			require.NoError(t, err)
			require.Equal(t, model.SettlementDestinationReference{ID: destination, Version: 2, ObservedAt: observed}, actual)
		})
	}
}
