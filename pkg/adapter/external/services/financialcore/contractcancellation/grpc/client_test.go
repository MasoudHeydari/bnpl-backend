package grpc

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	pb "github.com/parstis/bnpl-backend/gen/proto/financial/financingcancellation/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type cancellationServer struct {
	pb.UnimplementedFinancingCancellationServiceServer
	apply func(context.Context, *pb.ApplyFinancingCancellationRequest) (*pb.FinancingCancellationReceipt, error)
	get   func(context.Context, *pb.GetFinancingCancellationStatusRequest) (*pb.FinancingCancellationReceipt, error)
}

func (s *cancellationServer) ApplyFinancingCancellation(ctx context.Context, r *pb.ApplyFinancingCancellationRequest) (*pb.FinancingCancellationReceipt, error) {
	return s.apply(ctx, r)
}
func (s *cancellationServer) GetFinancingCancellationStatus(ctx context.Context, r *pb.GetFinancingCancellationStatusRequest) (*pb.FinancingCancellationReceipt, error) {
	return s.get(ctx, r)
}

func TestFinancingCancellationExactWireAndRecovery(t *testing.T) {
	ctx := trace.WithCorrelationID(context.Background(), "cancellation-correlation")
	cmd := contractcancellation.FinancingCancellationCommand{
		SourceType: "bnpl_contract_cancellation", SourceID: uuid.NewString(), SourceVersion: 1,
		MerchantEntitlementID: uuid.NewString(),
		Expected:              contractcancellation.ExpectedCancellationEffects{Currency: model.IRRCurrency, PrincipalMinor: 3_000_000, UpfrontRefundMinor: 1_000_000},
	}
	p := &pb.FinancingCancellationReceipt{
		CancellationId: uuid.NewString(), MerchantEntitlementId: cmd.MerchantEntitlementID, CommittedAt: timestamppb.New(time.Now().UTC()),
		DebtAdjustment: &pb.DebtAdjustmentReceipt{AdjustmentId: uuid.NewString(), ReducedPrincipal: &commonpb.Money{Currency: "IRR", AmountMinor: 3_000_000}},
		WalletRefund:   &pb.WalletRefundReceipt{WalletPostingId: uuid.NewString(), RefundedAmount: &commonpb.Money{Currency: "IRR", AmountMinor: 1_000_000}, WalletBalanceAfter: &commonpb.Money{Currency: "IRR", AmountMinor: 2_000_000}},
	}
	check := func(ctx context.Context, source *commonpb.BusinessSourceReference, ent string) error {
		md, _ := metadata.FromIncomingContext(ctx)
		if source.GetType() != cmd.SourceType || source.GetId() != cmd.SourceID || source.GetVersion() != cmd.SourceVersion || ent != cmd.MerchantEntitlementID || len(md.Get("x-correlation-id")) != 1 || md.Get("x-correlation-id")[0] != "cancellation-correlation" {
			return status.Error(codes.InvalidArgument, "wrong trusted command")
		}
		return nil
	}
	applyCalls, getCalls := 0, 0
	server := grpcclient.NewServer()
	listener := bufconn.Listen(1024 * 1024)
	pb.RegisterFinancingCancellationServiceServer(server, &cancellationServer{
		apply: func(ctx context.Context, r *pb.ApplyFinancingCancellationRequest) (*pb.FinancingCancellationReceipt, error) {
			if err := check(ctx, r.Source, r.MerchantEntitlementId); err != nil {
				return nil, err
			}
			applyCalls++
			if applyCalls == 1 {
				return nil, status.Error(codes.DeadlineExceeded, "lost response")
			}
			return p, nil
		},
		get: func(ctx context.Context, r *pb.GetFinancingCancellationStatusRequest) (*pb.FinancingCancellationReceipt, error) {
			if err := check(ctx, r.Source, r.MerchantEntitlementId); err != nil {
				return nil, err
			}
			getCalls++
			if getCalls == 1 {
				s, _ := status.New(codes.NotFound, "unknown").WithDetails(&errdetails.ErrorInfo{Domain: "financial", Reason: "financial.financing_cancellation.receipt_not_found"})
				return nil, s.Err()
			}
			return p, nil
		},
	})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpcclient.NewClient("passthrough:///cancellation", grpcclient.WithTransportCredentials(insecure.NewCredentials()), grpcclient.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	c, err := New(conn, time.Second)
	require.NoError(t, err)
	_, err = c.ApplyFinancingCancellation(ctx, cmd)
	require.ErrorIs(t, err, contractcancellation.ErrRetryableFailure)
	_, err = c.GetFinancingCancellationStatus(ctx, cmd)
	require.ErrorIs(t, err, contractcancellation.ErrReceiptNotFound)
	a, err := c.ApplyFinancingCancellation(ctx, cmd)
	require.NoError(t, err)
	b, err := c.GetFinancingCancellationStatus(ctx, cmd)
	require.NoError(t, err)
	require.Equal(t, a, b)
	require.NoError(t, b.Validate(cmd))
}

func TestCancellationReceiptRejectsMalformedEvidence(t *testing.T) {
	cmd := contractcancellation.FinancingCancellationCommand{SourceType: "bnpl_contract_cancellation", SourceID: uuid.NewString(), SourceVersion: 1, MerchantEntitlementID: uuid.NewString(), Expected: contractcancellation.ExpectedCancellationEffects{Currency: model.IRRCurrency, PrincipalMinor: 100}}
	p := &pb.FinancingCancellationReceipt{CancellationId: uuid.NewString(), MerchantEntitlementId: cmd.MerchantEntitlementID, CommittedAt: timestamppb.Now(), DebtAdjustment: &pb.DebtAdjustmentReceipt{AdjustmentId: uuid.NewString(), ReducedPrincipal: &commonpb.Money{Currency: "IRR", AmountMinor: 100}}}
	_, err := receipt(cmd, p)
	require.NoError(t, err)
	p.DebtAdjustment.ReducedPrincipal.AmountMinor = -1
	_, err = receipt(cmd, p)
	require.ErrorIs(t, err, contractcancellation.ErrAmbiguousFailure)
	p.DebtAdjustment.ReducedPrincipal.AmountMinor = 101
	_, err = receipt(cmd, p)
	require.ErrorIs(t, err, contractcancellation.ErrAmbiguousFailure)
	p.DebtAdjustment.ReducedPrincipal.AmountMinor = 100
	p.CommittedAt = nil
	_, err = receipt(cmd, p)
	require.ErrorIs(t, err, contractcancellation.ErrAmbiguousFailure)
	for _, code := range []codes.Code{codes.NotFound, codes.FailedPrecondition, codes.AlreadyExists, codes.PermissionDenied, codes.Unimplemented} {
		require.ErrorIs(t, rpcError(status.Error(code, "not authoritative"), true), contractcancellation.ErrAmbiguousFailure)
	}
}

func TestFinancingCancellationStructuredFailureNeverAuthorizesCompensation(t *testing.T) {
	for _, test := range []struct {
		code     codes.Code
		reason   string
		expected error
	}{
		{codes.NotFound, "receipt_not_found", contractcancellation.ErrReceiptNotFound},
		{codes.NotFound, "entitlement_not_verified", contractcancellation.ErrAmbiguousFailure},
		{codes.AlreadyExists, "already_cancelled", contractcancellation.ErrAmbiguousFailure},
		{codes.AlreadyExists, "operation_conflict", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "repayment_activity_exists", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "repayment_history_unknown", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "prior_reversal_exists", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "merchant_funds_unavailable", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "wallet_refund_not_supported", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "wallet_refund_destination_unapproved", contractcancellation.ErrAmbiguousFailure},
		{codes.FailedPrecondition, "wallet_refund_capacity_unavailable", contractcancellation.ErrAmbiguousFailure},
		{codes.Unavailable, "operation_in_progress", contractcancellation.ErrRetryableFailure},
		{codes.Unavailable, "outcome_unavailable", contractcancellation.ErrRetryableFailure},
	} {
		t.Run(test.reason, func(t *testing.T) {
			s, err := status.New(test.code, "arbitrary private text").WithDetails(&errdetails.ErrorInfo{Domain: "financial", Reason: "financial.financing_cancellation." + test.reason})
			require.NoError(t, err)
			got := rpcError(s.Err(), true)
			require.ErrorIs(t, got, test.expected)
			require.NotContains(t, got.Error(), "arbitrary private text")
			if test.expected != contractcancellation.ErrReceiptNotFound {
				require.Contains(t, got.Error(), test.reason)
			}
			if test.reason == "receipt_not_found" {
				require.ErrorIs(t, rpcError(s.Err(), false), contractcancellation.ErrAmbiguousFailure)
			}
		})
	}
}
