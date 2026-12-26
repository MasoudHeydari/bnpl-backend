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
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type testPositionLookupServer struct {
	businesssettlementv1.UnimplementedSettlementPositionLookupServiceServer
	onLookup func(context.Context, *businesssettlementv1.LookupSettlementPositionRequest) (*businesssettlementv1.LookupSettlementPositionResponse, error)
}

func (s testPositionLookupServer) LookupSettlementPosition(
	ctx context.Context,
	req *businesssettlementv1.LookupSettlementPositionRequest,
) (*businesssettlementv1.LookupSettlementPositionResponse, error) {
	return s.onLookup(ctx, req)
}

func TestSettlementPositionLookupOfficialWire(t *testing.T) {
	entitlement := model.ExternalMerchantEntitlementID(uuid.New())
	position := uuid.New()
	active := func(id string, version int64) *businesssettlementv1.LookupSettlementPositionResponse {
		return &businesssettlementv1.LookupSettlementPositionResponse{
			Outcome: &businesssettlementv1.LookupSettlementPositionResponse_Active{
				Active: &businesssettlementv1.ActiveSettlementPosition{PositionId: id, PositionVersion: version},
			},
		}
	}
	negative := func(reason businesssettlementv1.SettlementPositionUnavailable_Reason) *businesssettlementv1.LookupSettlementPositionResponse {
		return &businesssettlementv1.LookupSettlementPositionResponse{
			Outcome: &businesssettlementv1.LookupSettlementPositionResponse_NotEligible{
				NotEligible: &businesssettlementv1.SettlementPositionUnavailable{Reason: reason},
			},
		}
	}

	for _, tc := range []struct {
		name    string
		reply   *businesssettlementv1.LookupSettlementPositionResponse
		rpcErr  error
		want    extmerchantsettlement.PositionLookupResult
		wantErr bool
	}{
		{name: "active current version", reply: active(position.String(), 17), want: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: position, Version: 17}}},
		{name: "no active", reply: negative(businesssettlementv1.SettlementPositionUnavailable_NO_ACTIVE_POSITION), want: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}},
		{name: "ineligible", reply: negative(businesssettlementv1.SettlementPositionUnavailable_ACTIVE_POSITION_INELIGIBLE), want: extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupIneligible}},
		{name: "unspecified", reply: negative(businesssettlementv1.SettlementPositionUnavailable_REASON_UNSPECIFIED), wantErr: true},
		{name: "unknown enum", reply: negative(businesssettlementv1.SettlementPositionUnavailable_Reason(99)), wantErr: true},
		{name: "missing oneof", reply: &businesssettlementv1.LookupSettlementPositionResponse{}, wantErr: true},
		{name: "zero identifier", reply: active(uuid.Nil.String(), 2), wantErr: true},
		{name: "malformed wrapper", reply: active("x"+position.String()+"y", 2), wantErr: true},
		{name: "invalid version", reply: active(position.String(), 0), wantErr: true},
		{name: "unavailable", rpcErr: status.Error(codes.Unavailable, "temporary"), wantErr: true},
		{name: "deadline", rpcErr: status.Error(codes.DeadlineExceeded, "temporary"), wantErr: true},
		{name: "permission", rpcErr: status.Error(codes.PermissionDenied, "denied"), wantErr: true},
		{name: "not found", rpcErr: status.Error(codes.NotFound, "missing or another workload"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newPositionLookupTestClient(t, testPositionLookupServer{
				onLookup: func(ctx context.Context, req *businesssettlementv1.LookupSettlementPositionRequest) (*businesssettlementv1.LookupSettlementPositionResponse, error) {
					md, _ := metadata.FromIncomingContext(ctx)
					if req.GetMerchantEntitlementId() != entitlement.String() || len(md.Get(correlationMetadataKey)) != 1 {
						return nil, status.Error(codes.InvalidArgument, "unexpected entitlement or correlation")
					}

					return tc.reply, tc.rpcErr
				},
			})
			got, err := client.LookupSettlementPosition(withTestCorrelation(t.Context()), entitlement)
			if tc.wantErr {
				require.Error(t, err)
				require.False(t, got.IsValid())
				require.Empty(t, got.Outcome)
				return
			}

			require.NoError(t, err)
			require.True(t, got.IsValid())
			require.Equal(t, tc.want, got)
		})
	}

	t.Run("zero input never calls FC", func(t *testing.T) {
		client := newPositionLookupTestClient(t, testPositionLookupServer{
			onLookup: func(context.Context, *businesssettlementv1.LookupSettlementPositionRequest) (*businesssettlementv1.LookupSettlementPositionResponse, error) {
				t.Error("zero entitlement reached FC")
				return nil, status.Error(codes.Internal, "unexpected call")
			},
		})
		_, err := client.LookupSettlementPosition(withTestCorrelation(t.Context()), model.ExternalMerchantEntitlementID{})
		require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	})
}

func newPositionLookupTestClient(t *testing.T, handler testPositionLookupServer) *Client {
	t.Helper()
	listener := bufconn.Listen(bufconnSize)
	server := grpc.NewServer()
	businesssettlementv1.RegisterSettlementPositionLookupServiceServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
	})

	conn, err := grpc.NewClient(
		"passthrough:///settlement-position-lookup-test",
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
