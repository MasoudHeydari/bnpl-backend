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
	"google.golang.org/protobuf/proto"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/common/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type testBusinessSettlementServer struct {
	businesssettlementv1.UnimplementedBusinessSettlementServiceServer
	onActivate func(*businesssettlementv1.ActivateNewPositionRequest) (*businesssettlementv1.ActivateNewPositionResponse, error)
	onRequest  func(*businesssettlementv1.RequestSettlementRequest) (*businesssettlementv1.RequestApprovedSettlementResponse, error)
}

func (s testBusinessSettlementServer) ActivateNewPosition(
	ctx context.Context,
	req *businesssettlementv1.ActivateNewPositionRequest,
) (*businesssettlementv1.ActivateNewPositionResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if values := md.Get(correlationMetadataKey); len(values) != 1 || values[0] != "corr-test" {
		return nil, status.Error(codes.InvalidArgument, "expected exactly one correlation ID")
	}

	return s.onActivate(req)
}

func (s testBusinessSettlementServer) RequestSettlement(
	ctx context.Context,
	req *businesssettlementv1.RequestSettlementRequest,
) (*businesssettlementv1.RequestApprovedSettlementResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if values := md.Get(correlationMetadataKey); len(values) != 1 || values[0] != "corr-test" {
		return nil, status.Error(codes.InvalidArgument, "expected exactly one correlation ID")
	}

	return s.onRequest(req)
}

func TestBusinessSettlementWireReplay(t *testing.T) {
	merchant := model.ExternalMerchantID{1}
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{2}, Version: 2, ObservedAt: time.Unix(1, 0),
	}
	activateID, positionID, settlementID := uuid.New(), uuid.New(), uuid.New()
	const entitlement = "1a4b7f55-efdb-4ffb-bdfd-ba56ac404600"
	wantActivate := &businesssettlementv1.ActivateNewPositionRequest{
		RequestId: activateID.String(), PositionId: positionID.String(), MerchantId: merchant.String(),
		MerchantEntitlementId: entitlement, ExpectedPositionVersion: 1,
	}
	wantSettlement := &businesssettlementv1.RequestSettlementRequest{
		RequestId: settlementID.String(), MerchantId: merchant.String(), MerchantEntitlementId: entitlement,
		Amount:     &financialcommonv1.Money{Currency: "IRR", AmountMinor: 30_000},
		SourceType: "test-contract", SourceId: "contract-test", SourceVersion: 1,
		PositionId: positionID.String(), PositionVersion: 2,
		DestinationId: destination.ID.String(), DestinationVersion: 2, ProviderCode: "accepted-test-provider",
	}
	ctx := withTestCorrelation(t.Context())

	t.Run("success replay uses the same wire values", func(t *testing.T) {
		client := newBusinessSettlementTestClient(t, testBusinessSettlementServer{
			onActivate: func(req *businesssettlementv1.ActivateNewPositionRequest) (*businesssettlementv1.ActivateNewPositionResponse, error) {
				if !proto.Equal(wantActivate, req) {
					return nil, status.Error(codes.InvalidArgument, "wrong activate command")
				}

				return &businesssettlementv1.ActivateNewPositionResponse{
					RequestId: req.GetRequestId(), PositionId: req.GetPositionId(), AcceptedPositionVersion: 2,
				}, nil
			},
			onRequest: func(req *businesssettlementv1.RequestSettlementRequest) (*businesssettlementv1.RequestApprovedSettlementResponse, error) {
				if !proto.Equal(wantSettlement, req) {
					return nil, status.Error(codes.InvalidArgument, "wrong settlement command")
				}

				return &businesssettlementv1.RequestApprovedSettlementResponse{
					AllocationId: uuid.NewSHA1(settlementID, []byte("allocation")).String(), PayoutId: uuid.NewSHA1(settlementID, []byte("payout")).String(), PayoutAttemptId: uuid.NewSHA1(settlementID, []byte("attempt")).String(),
				}, nil
			},
		})
		for range 2 {
			position, err := client.ActivateNewPosition(ctx, NewPositionCommand{
				RequestID: activateID, PositionID: positionID, MerchantID: merchant, EntitlementID: entitlement,
			})
			require.NoError(t, err)
			require.Equal(t, SettlementPosition{ID: positionID, Version: 2}, position)
			accepted, err := client.RequestSettlement(ctx, SettlementCommand{
				RequestID: settlementID, MerchantID: merchant, EntitlementID: entitlement,
				AmountMinor: 30_000, Currency: "IRR", SourceType: "test-contract", SourceID: "contract-test", SourceVersion: 1,
				Position: position, Destination: destination, ProviderCode: "accepted-test-provider",
			})
			require.NoError(t, err)
			require.Equal(t, SettlementAcceptance{AllocationID: uuid.NewSHA1(settlementID, []byte("allocation")).String(), PayoutID: uuid.NewSHA1(settlementID, []byte("payout")).String(), PayoutAttemptID: uuid.NewSHA1(settlementID, []byte("attempt")).String()}, accepted)
		}
	})

	t.Run("provider required and precondition is not retried", func(t *testing.T) {
		calls := make(chan struct{}, 10)
		client := newBusinessSettlementTestClient(t, testBusinessSettlementServer{
			onRequest: func(*businesssettlementv1.RequestSettlementRequest) (*businesssettlementv1.RequestApprovedSettlementResponse, error) {
				calls <- struct{}{}
				return nil, status.Error(codes.FailedPrecondition, "a generic rejection")
			},
		})
		input := SettlementCommand{
			RequestID: settlementID, MerchantID: merchant, EntitlementID: entitlement,
			AmountMinor: 30_000, Currency: "IRR", SourceType: "test-contract", SourceID: "contract-test", SourceVersion: 1,
			Position: SettlementPosition{ID: positionID, Version: 2}, Destination: destination,
		}
		_, err := client.RequestSettlement(ctx, input)
		require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)
		require.Empty(t, calls)

		input.ProviderCode = "accepted-test-provider"
		_, err = client.RequestSettlement(ctx, input)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		require.Len(t, calls, 1)
	})

	t.Run("entitlement carries the same pinned revision", func(t *testing.T) {
		req := MerchantEntitlementRequest(extcheckoutpayment.RecordMerchantEntitlementInput{SettlementDestination: &destination})
		require.Equal(t, destination.ID.String(), req.GetSettlementDestination().GetDestinationId())
		require.Equal(t, destination.Version, req.GetSettlementDestination().GetDestinationVersion())
		require.Nil(t, req.CollectedCashPaymentIntentId)
		require.Nil(t, MerchantEntitlementRequest(extcheckoutpayment.RecordMerchantEntitlementInput{}).GetSettlementDestination())
	})
}

func newBusinessSettlementTestClient(t *testing.T, handler testBusinessSettlementServer) *Client {
	t.Helper()
	listener := bufconn.Listen(bufconnSize)
	server := grpc.NewServer()
	businesssettlementv1.RegisterBusinessSettlementServiceServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
	})

	conn, err := grpc.NewClient(
		"passthrough:///business-settlement-test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	client, err := New(conn, time.Second, cbnoop.New(), lognoop.New(), "")
	require.NoError(t, err)

	return client
}
