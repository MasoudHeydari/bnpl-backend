package grpc

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	wire "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	cbgobreaker "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/gobreaker"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestBusinessSettlementDialDoesNotMultiplyWriteHandlers(t *testing.T) {
	listener := bufconn.Listen(bufconnSize)
	server := wire.NewServer()
	var activationCalls, settlementCalls atomic.Int32
	positionID, activationID, payoutID := uuid.New(), uuid.New(), uuid.New()
	entitlementID := uuid.NewString()
	merchant := model.ExternalMerchantID{1}
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID{2}, Version: 2, ObservedAt: time.Unix(1, 0)}
	businesssettlementv1.RegisterBusinessSettlementServiceServer(server, testBusinessSettlementServer{
		onActivate: func(request *businesssettlementv1.ActivateNewPositionRequest) (*businesssettlementv1.ActivateNewPositionResponse, error) {
			activationCalls.Add(1)
			if request.RequestId != activationID.String() || request.PositionId != positionID.String() || request.MerchantEntitlementId != entitlementID {
				return nil, status.Error(codes.InvalidArgument, "activation changed")
			}
			return nil, status.Error(codes.Unavailable, "test server unavailable")
		},
		onRequest: func(request *businesssettlementv1.RequestSettlementRequest) (*businesssettlementv1.RequestApprovedSettlementResponse, error) {
			settlementCalls.Add(1)
			if request.RequestId != payoutID.String() || request.PositionId != positionID.String() || request.MerchantEntitlementId != entitlementID || request.DestinationId != destination.ID.String() || request.DestinationVersion != 2 || request.Amount.GetAmountMinor() != 10000 {
				return nil, status.Error(codes.InvalidArgument, "payout changed")
			}
			return nil, status.Error(codes.Unavailable, "test server unavailable")
		},
	})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	// Supply a deliberately aggressive service policy. The production FC
	// Dial helper must still produce only one handler entry per authorisation.
	conn, err := Dial("passthrough:///financial-budget-test", true, TLSConfig{},
		wire.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		wire.WithDefaultServiceConfig(`{"methodConfig":[{"name":[{"service":"parstis.financial.businesssettlement.v1.BusinessSettlementService"}],"retryPolicy":{"maxAttempts":4,"initialBackoff":"0.001s","maxBackoff":"0.01s","backoffMultiplier":2,"retryableStatusCodes":["UNAVAILABLE"]}}]}`))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client, err := New(conn, time.Second, cbnoop.New(), lognoop.New(), "")
	require.NoError(t, err)
	ctx := withTestCorrelation(t.Context())
	for i := 1; i <= 8; i++ {
		_, err := client.ActivateNewPosition(ctx, NewPositionCommand{RequestID: activationID, PositionID: positionID, MerchantID: merchant, EntitlementID: entitlementID})
		require.Error(t, err)
		_, err = client.RequestSettlement(ctx, SettlementCommand{RequestID: payoutID, MerchantID: merchant, EntitlementID: entitlementID,
			AmountMinor: 10000, Currency: "IRR", SourceType: "bnpl_contract", SourceID: "test", SourceVersion: 1,
			Position: SettlementPosition{ID: positionID, Version: 2}, Destination: destination, ProviderCode: "test-provider"})
		require.Error(t, err)
		require.EqualValues(t, i, activationCalls.Load())
		require.EqualValues(t, i, settlementCalls.Load())
	}
}

func TestBusinessSettlementBreakerOpenAndHalfOpenDoesNotRetry(t *testing.T) {
	listener := bufconn.Listen(bufconnSize)
	server := wire.NewServer()
	var calls atomic.Int32
	started := make(chan struct{})
	unblock := make(chan struct{})
	defer func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	}()
	businesssettlementv1.RegisterBusinessSettlementServiceServer(server, testBusinessSettlementServer{
		onActivate: func(*businesssettlementv1.ActivateNewPositionRequest) (*businesssettlementv1.ActivateNewPositionResponse, error) {
			if calls.Add(1) == 2 {
				close(started)
				<-unblock
			}
			return nil, status.Error(codes.Unavailable, "test server unavailable")
		},
	})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	conn, err := Dial("passthrough:///financial-breaker-test", true, TLSConfig{},
		wire.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	// gobreaker owns its real timer; financial clock tests separately control
	// durable authorization and scheduling. Synchronize handler entries.
	breaker := cbgobreaker.New(cbgobreaker.Config{MaxRequests: 1, FailureThreshold: 1, Timeout: time.Second})
	client, err := New(conn, 5*time.Second, breaker, lognoop.New(), "")
	require.NoError(t, err)
	ctx := withTestCorrelation(t.Context())
	input := NewPositionCommand{RequestID: uuid.New(), PositionID: uuid.New(), MerchantID: model.ExternalMerchantID{1}, EntitlementID: uuid.NewString()}
	assertTransient := func(err error) {
		t.Helper()
		var failure *extcheckoutpayment.ClassifiedFailure
		require.True(t, errors.As(err, &failure), "%v", err)
		require.Equal(t, extcheckoutpayment.FailureClassTransient, failure.Class)
	}
	_, err = client.ActivateNewPosition(ctx, input)
	assertTransient(err)
	_, err = client.ActivateNewPosition(ctx, input)
	assertTransient(err)
	require.EqualValues(t, 1, calls.Load(), "open circuit does not enter handler")
	done := make(chan error, 1)
	go func() {
		select {
		case <-time.After(time.Second + 20*time.Millisecond):
		case <-ctx.Done():
			done <- ctx.Err()
			return
		}
		_, err := client.ActivateNewPosition(ctx, input)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("half-open probe did not enter its handler")
	}
	_, err = client.ActivateNewPosition(ctx, input)
	assertTransient(err)
	require.EqualValues(t, 2, calls.Load(), "half-open capacity refusal does not enter handler")
	close(unblock)
	assertTransient(<-done)
}
