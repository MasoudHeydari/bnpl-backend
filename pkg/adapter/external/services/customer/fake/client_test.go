//go:build development

package fake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
)

func TestSampleCustomerCoversUnconsumedGetCustomer(t *testing.T) {
	t.Parallel()

	const sample = "../../../../../../configs/fakes/customer.yaml"
	_, err := New(sample)
	require.NoError(t, err)
	service := pb.File_customer_reference_v1_customer_proto.Services().ByName("CustomerReferenceService")
	conn, err := fakereply.Load(sample, service)
	require.NoError(t, err)

	client := pb.NewCustomerReferenceServiceClient(conn)
	out, err := client.GetCustomer(t.Context(), &pb.GetCustomerRequest{CustomerId: "8a000001-0000-4000-8000-000000000001"})
	require.NoError(t, err)
	require.Equal(t, pb.CustomerStatus_CUSTOMER_STATUS_ACTIVE, out.GetStatus())

	_, err = client.GetCustomer(t.Context(), &pb.GetCustomerRequest{CustomerId: "does-not-exist"})
	require.Equal(t, codes.NotFound, status.Code(err))

	const missingRPC = `version: 1
services:
  parstis.customer.reference.v1.CustomerReferenceService:
    methods:
      GetNotificationContact:
        otherwise:
          error:
            code: NOT_FOUND
            message: Synthetic reference outcome
      ResolveCustomerBySubject:
        otherwise:
          error:
            code: NOT_FOUND
            message: Synthetic reference outcome
      ResolveCustomerByMobile:
        otherwise:
          error: {code: NOT_FOUND, message: Synthetic reference outcome}
`
	_, err = fakereply.Parse(strings.NewReader(missingRPC), service)
	require.Error(t, err)
}
