package grpc

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

type collectionCommandServer struct {
	pb.UnimplementedCollectionPaymentServiceServer
	release func(*pb.ReleaseUnstartedCollectionPaymentRequest) (*pb.ReleaseUnstartedCollectionPaymentResponse, error)
	admit   func(*pb.AdmitCollectionSepRetryRequest) (*pb.CollectionSepRetryAdmission, error)
	replace func(*pb.StartCollectionSepReplacementRequest) (*pb.StartCollectionSepReplacementResponse, error)
}

func (s *collectionCommandServer) ReleaseUnstartedCollectionPayment(_ context.Context, r *pb.ReleaseUnstartedCollectionPaymentRequest) (*pb.ReleaseUnstartedCollectionPaymentResponse, error) {
	return s.release(r)
}
func (s *collectionCommandServer) AdmitCollectionSepRetry(_ context.Context, r *pb.AdmitCollectionSepRetryRequest) (*pb.CollectionSepRetryAdmission, error) {
	return s.admit(r)
}
func (s *collectionCommandServer) StartCollectionSepReplacement(_ context.Context, r *pb.StartCollectionSepReplacementRequest) (*pb.StartCollectionSepReplacementResponse, error) {
	return s.replace(r)
}

func TestCollectionV10CommandsThroughGeneratedGRPC(t *testing.T) {
	ctx := trace.WithCorrelationID(context.Background(), uuid.NewString())
	listener := bufconn.Listen(1024 * 1024)
	server := grpcclient.NewServer()
	id, oldIntent, oldAttempt, grant := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	consent := model.SepRetryConsent{OperationID: uuid.New(), Mode: model.SepRetryNeverDispatched, DisclosureVersion: model.SepRetryNeverDispatched.DisclosureVersion(), Confirmed: true, EvidenceSHA256: strings.Repeat("f", 64)}
	h := &collectionCommandServer{}
	h.release = func(r *pb.ReleaseUnstartedCollectionPaymentRequest) (*pb.ReleaseUnstartedCollectionPaymentResponse, error) {
		if r.CollectionPaymentId != id || r.ExpectedSnapshotRevision != 3 {
			return nil, status.Error(codes.InvalidArgument, "bad release")
		}
		return &pb.ReleaseUnstartedCollectionPaymentResponse{CollectionPaymentId: id, SnapshotRevision: 3, ReleasedAt: timestamppb.New(now)}, nil
	}
	h.admit = func(r *pb.AdmitCollectionSepRetryRequest) (*pb.CollectionSepRetryAdmission, error) {
		if r.CollectionPaymentId != id || r.ExpectedSnapshotRevision != 3 || r.PreviousPaymentIntentId != oldIntent || r.PreviousPaymentAttemptId != oldAttempt || r.OperationId != consent.OperationID.String() || r.ConsentEvidenceSha256 != consent.EvidenceSHA256 || !r.CustomerConfirmedRetry || r.DisclosureVersion != consent.DisclosureVersion {
			return nil, status.Error(codes.InvalidArgument, "bad scope")
		}
		return &pb.CollectionSepRetryAdmission{AdmissionId: grant, CollectionPaymentId: id, SnapshotRevision: 3, PreviousPaymentIntentId: oldIntent, PreviousPaymentAttemptId: oldAttempt, RetryMode: r.RetryMode, AcceptedAt: timestamppb.New(now), Status: pb.CollectionSepRetryAdmissionStatus_COLLECTION_SEP_RETRY_ADMISSION_STATUS_RECORDED_UNCONSUMED}, nil
	}
	newIntent, newAttempt, newSession := uuid.NewString(), uuid.NewString(), uuid.NewString()
	h.replace = func(r *pb.StartCollectionSepReplacementRequest) (*pb.StartCollectionSepReplacementResponse, error) {
		if r.AdmissionId != grant || r.PreviousPaymentIntentId != oldIntent || r.GetStart().GetIdempotencyKey() != "same-key" || r.GetStart().GetExpectedSnapshotRevision() != 3 || r.GetStart().GetReturnUrls().GetSuccessUrl() != "https://localhost/success" {
			return nil, status.Error(codes.InvalidArgument, "bad replacement")
		}
		return &pb.StartCollectionSepReplacementResponse{CollectionPaymentId: id, PaymentIntentId: newIntent, PaymentAttemptId: newAttempt, PaymentSessionId: newSession}, nil
	}
	pb.RegisterCollectionPaymentServiceServer(server, h)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	conn, err := grpcclient.NewClient("passthrough:///collection-bufconn", grpcclient.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }), grpcclient.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	c, err := New(conn, time.Second, lognoop.New())
	require.NoError(t, err)
	identity := external.ReleaseInput{CollectionPaymentID: id, SnapshotRevision: 3}
	released, err := c.ReleaseUnstarted(ctx, identity)
	require.NoError(t, err)
	require.True(t, now.Equal(released.ReleasedAt))
	grantResult, err := c.AdmitCollectionSepRetry(ctx, external.AdmitSepRetryInput{ReleaseInput: identity, PreviousPaymentIntentID: oldIntent, PreviousPaymentAttemptID: oldAttempt, Consent: consent})
	require.NoError(t, err)
	require.Equal(t, grant, grantResult.ID)
	i := external.StartSepReplacementInput{ReleaseInput: identity, AdmissionID: grant, PreviousPaymentIntentID: oldIntent, PreviousPaymentAttemptID: oldAttempt, Mode: consent.Mode, ProviderCode: "sep", IdempotencyKey: "same-key", URLs: external.ReturnURLs{Success: "https://localhost/success", Failure: "https://localhost/failure", Cancel: "https://localhost/cancel"}}
	replaced, err := c.StartCollectionSepReplacement(ctx, i)
	require.NoError(t, err)
	require.Equal(t, newAttempt, replaced.PaymentAttemptID)
	st, err := status.New(codes.FailedPrecondition, "refusal").WithDetails(&errdetails.ErrorInfo{Domain: "financial", Reason: "financial.collection_sep_retry.not_eligible"})
	require.NoError(t, err)
	mapped := MapCollectionCommandError(lognoop.New(), "test", st.Err())
	var classified *external.SepRetryFailure
	require.ErrorAs(t, mapped, &classified)
	require.Equal(t, "financial.collection_sep_retry.not_eligible", classified.Reason)
}
