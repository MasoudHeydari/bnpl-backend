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

// TestCustomerFixturesAgreeAcrossLookups runs the actual fake transport with
// both catalogs. It checks consumer fixtures, not the live Customer provider.
func TestCustomerFixturesAgreeAcrossLookups(t *testing.T) {
	t.Parallel()

	const subjectPrefix = "8b000001-0000-4000-8000-000000000"
	const customerPrefix = "8a000001-0000-4000-8000-000000000"
	const mobilePrefix = "+989120000"
	const active = pb.CustomerStatus_CUSTOMER_STATUS_ACTIVE
	service := pb.File_customer_reference_v1_customer_proto.Services().ByName("CustomerReferenceService")
	for name, path := range map[string]string{
		"development": "../../../../../../configs/fakes/customer.yaml",
		"e2e":         "../../../../../../test/e2e/testdata/fake_providers/customers.yaml",
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := fakereply.Load(path, service)
			require.NoError(t, err)

			client := pb.NewCustomerReferenceServiceClient(conn)
			ctx := t.Context()
			for _, fixture := range []struct {
				suffix       string
				nationalCode string
			}{
				{"001", "1000000014"},
				{"002", "1000000028"},
				{"003", "1000000036"},
				{"004", "1000000044"},
			} {
				t.Run(fixture.suffix, func(t *testing.T) {
					bySubject, err := client.ResolveCustomerBySubject(ctx, &pb.ResolveCustomerBySubjectRequest{
						SubjectId: subjectPrefix + fixture.suffix,
					})
					require.NoError(t, err)
					require.Equal(t, customerPrefix+fixture.suffix, bySubject.GetCustomerId())
					require.Equal(t, active, bySubject.GetStatus())
					require.NotNil(t, bySubject.NationalCode)
					require.Equal(t, fixture.nationalCode, bySubject.GetNationalCode())

					byMobile, err := client.ResolveCustomerByMobile(ctx, &pb.ResolveCustomerByMobileRequest{
						MobileNumber: mobilePrefix + fixture.suffix,
					})
					require.NoError(t, err)
					require.Equal(t, bySubject.GetCustomerId(), byMobile.GetCustomerId())
					require.Equal(t, bySubject.GetStatus(), byMobile.GetStatus())
					require.Equal(t, bySubject.GetNationalCode(), byMobile.GetNationalCode())
				})
			}

			other, err := client.ResolveCustomerBySubject(ctx, &pb.ResolveCustomerBySubjectRequest{SubjectId: subjectPrefix + "005"})
			require.NoError(t, err)
			require.Equal(t, customerPrefix+"005", other.GetCustomerId())
			require.Equal(t, active, other.GetStatus())
			require.NotNil(t, other.NationalCode)
			require.Equal(t, "1000000014", other.GetNationalCode())

			unverified, err := client.ResolveCustomerBySubject(ctx, &pb.ResolveCustomerBySubjectRequest{SubjectId: subjectPrefix + "006"})
			require.NoError(t, err)
			require.Equal(t, customerPrefix+"006", unverified.GetCustomerId())
			require.Equal(t, active, unverified.GetStatus())
			require.Nil(t, unverified.NationalCode)

			_, err = client.ResolveCustomerByMobile(ctx, &pb.ResolveCustomerByMobileRequest{MobileNumber: mobilePrefix + "006"})
			require.Equal(t, codes.NotFound, status.Code(err))

			for _, suffix := range []string{"001", "002", "003", "004", "005", "006"} {
				out, err := client.GetCustomer(ctx, &pb.GetCustomerRequest{CustomerId: customerPrefix + suffix})
				require.NoError(t, err)
				require.Equal(t, customerPrefix+suffix, out.GetCustomerId())
				require.Equal(t, active, out.GetStatus())
			}
		})
	}
}
