package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	wire "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	ref "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/gobreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type referenceErrorConn struct {
	wire.ClientConnInterface
	response proto.Message
	err      error
	calls    []string
}

func (c *referenceErrorConn) Invoke(
	_ context.Context,
	method string,
	_ any,
	reply any,
	_ ...wire.CallOption,
) error {
	c.calls = append(c.calls, method)
	if c.err != nil {
		return c.err
	}

	response, ok := reply.(proto.Message)
	if !ok {
		return status.Error(codes.Internal, "unexpected test response type")
	}

	proto.Merge(response, c.response)

	return nil
}

func TestReferenceBreakerCountsMalformedOKNotBusinessOutcomes(t *testing.T) {
	t.Parallel()

	const privateText = "synthetic private data"

	mid := mustMerchantID(t, "10000000-0000-4000-8000-000000000001")
	ctx := context.Background()
	merchantReference := &ref.GetMerchantResponse{
		Merchant: &ref.MerchantReference{
			MerchantId:           mid.String(),
			ContractingSubjectId: "10000000-0000-4000-8000-000000000002",
			TradeName:            privateText,
			OperationalStatus:    ref.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_SUSPENDED,
			MerchantVersion:      1,
		},
		ObservedAt: timestamppb.New(time.Unix(1, 0)),
	}
	notFound, err := status.New(codes.NotFound, privateText).WithDetails(&errdetails.ErrorInfo{
		Domain:   referenceErrorDomain,
		Reason:   "MERCHANT_NOT_FOUND",
		Metadata: map[string]string{"private": privateText},
	})
	require.NoError(t, err)

	conn := &referenceErrorConn{response: merchantReference}
	breaker := gobreaker.New(gobreaker.Config{FailureThreshold: 1, Timeout: time.Minute})
	commercial, err := NewReferenceClient(conn, time.Second, breaker)
	require.NoError(t, err)

	for range 2 {
		conn.err = notFound.Err()
		got, gotErr := commercial.GetMerchant(ctx, mid)
		require.Zero(t, got)
		require.ErrorIs(t, gotErr, merchant.ErrReferenceNotFound)
		require.NotContains(t, gotErr.Error(), privateText)

		conn.err = nil
		got, gotErr = commercial.GetMerchant(ctx, mid)
		require.NoError(t, gotErr)
		require.Equal(t, merchant.OperationalStatusSuspended, got.CommercialStatus)
	}

	merchantReference.Merchant.ContractingSubjectId = ""
	got, err := commercial.GetMerchant(ctx, mid)
	require.Zero(t, got)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
	require.NotContains(t, err.Error(), privateText)

	_, err = commercial.GetMerchant(ctx, mid)
	require.ErrorIs(t, err, merchant.ErrDependencyUnavailable)
	require.Len(t, conn.calls, 5)
}

func TestLegalBreakerCountsMalformedOKNotDeclaredLegalPreconditions(t *testing.T) {
	t.Parallel()

	mid := mustMerchantID(t, "10000000-0000-4000-8000-000000000001")
	sid, err := model.ParseExternalSubjectID("10000000-0000-4000-8000-000000000002")
	require.NoError(t, err)

	conn := &referenceErrorConn{
		response: &ref.GetMerchantLegalReferenceResponse{MerchantId: mid.String()},
	}
	breaker := gobreaker.New(gobreaker.Config{FailureThreshold: 1, Timeout: time.Minute})
	legal, err := NewLegalReferenceClient(conn, time.Second, breaker)
	require.NoError(t, err)

	ctx := context.Background()
	for _, tc := range []struct {
		reason string
		want   error
	}{
		{"LEGAL_DATA_NOT_VERIFIED", merchant.ErrLegalDataNotVerified},
		{"CONTRACTING_SUBJECT_MISMATCH", merchant.ErrContractingSubjectMismatch},
	} {
		s, err := status.New(codes.FailedPrecondition, "private provider data").WithDetails(&errdetails.ErrorInfo{
			Domain: referenceErrorDomain,
			Reason: tc.reason,
		})
		require.NoError(t, err)
		conn.err = s.Err()
		_, err = legal.GetMerchantLegalReference(ctx, mid, sid)
		require.ErrorIs(t, err, tc.want)
		require.NotContains(t, err.Error(), "private provider data")
	}

	conn.err = nil
	got, err := legal.GetMerchantLegalReference(ctx, mid, sid)
	require.Zero(t, got)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)

	_, err = legal.GetMerchantLegalReference(ctx, mid, sid)
	require.ErrorIs(t, err, merchant.ErrDependencyUnavailable)
	require.Len(t, conn.calls, 3)
}

func TestReferenceTransportAndLocalRequestErrorsAreDistinct(t *testing.T) {
	t.Parallel()

	mid := mustMerchantID(t, "10000000-0000-4000-8000-000000000001")
	ctx := context.Background()
	for _, tc := range []struct {
		code codes.Code
		want error
	}{
		{codes.Unavailable, merchant.ErrDependencyUnavailable},
		{codes.Unimplemented, merchant.ErrProtocolFailure},
		{codes.PermissionDenied, merchant.ErrWorkloadUnauthorized},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			conn := &referenceErrorConn{err: status.Error(tc.code, "private provider data")}
			breaker := gobreaker.New(gobreaker.Config{FailureThreshold: 10})
			client, err := NewReferenceClient(conn, time.Second, breaker)
			require.NoError(t, err)

			_, err = client.GetMerchant(ctx, model.ExternalMerchantID{})
			require.ErrorIs(t, err, merchant.ErrInvalidRequest)
			_, err = client.GetOutlet(ctx, mid, model.ExternalOutletID{})
			require.ErrorIs(t, err, merchant.ErrInvalidRequest)
			_, err = client.ListMerchantOutlets(ctx, mid, 101, "")
			require.ErrorIs(t, err, merchant.ErrInvalidRequest)
			require.Empty(t, conn.calls)

			_, err = client.GetMerchant(ctx, mid)
			require.ErrorIs(t, err, tc.want)
			require.NotContains(t, err.Error(), "private provider data")
			require.Equal(t, []string{ref.MerchantReferenceService_GetMerchant_FullMethodName}, conn.calls)
		})
	}
}

func TestListOutletsRejectsMalformedPagination(t *testing.T) {
	t.Parallel()

	mid := mustMerchantID(t, "10000000-0000-4000-8000-000000000001")
	observed := timestamppb.New(time.Unix(1, 0))
	for _, tc := range []struct {
		name     string
		response *ref.ListOutletsResponse
	}{
		{"missing observation", &ref.ListOutletsResponse{}},
		{"empty page with cursor", &ref.ListOutletsResponse{NextPageToken: "next", ObservedAt: observed}},
		{"repeated cursor", &ref.ListOutletsResponse{Outlets: []*ref.OutletReference{{}}, NextPageToken: "prior", ObservedAt: observed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toListOutletsResult(tc.response, mid, 1, "prior")
			require.ErrorIs(t, err, merchant.ErrProtocolFailure)
		})
	}

	got, err := toListOutletsResult(&ref.ListOutletsResponse{ObservedAt: observed}, mid, 1, "prior")
	require.NoError(t, err)
	require.Empty(t, got.Outlets)
	require.Empty(t, got.NextPageToken)
}
