//go:build development

package fakereply

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	customerv1 "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
)

var customerService = customerv1.File_customer_reference_v1_customer_proto.Services().ByName("CustomerReferenceService")

const customerFixture = `
version: 1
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
        rules:
          - match: {mobileNumber: "+989120000001"}
            response: {customer_id: synthetic, status: CUSTOMER_STATUS_ACTIVE}
          - match: {mobile_number: "+989120000002"}
            error:
              code: UNAVAILABLE
              message: synthetic unavailable
              details:
                - "@type": type.googleapis.com/google.rpc.ErrorInfo
                  domain: example.test
                  reason: FIXTURE_OUTAGE
        otherwise:
          error: {code: NOT_FOUND, message: synthetic absent}
      GetCustomer:
        otherwise:
          response: {customer_id: synthetic, status: CUSTOMER_STATUS_ACTIVE}
`

func TestGeneratedClientMappingAndStatusDetails(t *testing.T) {
	t.Parallel()

	conn, err := Parse(strings.NewReader(customerFixture), customerService)
	require.NoError(t, err)
	client := customerv1.NewCustomerReferenceServiceClient(conn)

	row, err := client.ResolveCustomerByMobile(t.Context(), &customerv1.ResolveCustomerByMobileRequest{MobileNumber: "+989120000001"})
	require.NoError(t, err)
	require.Equal(t, "synthetic", row.GetCustomerId())
	require.Equal(t, customerv1.CustomerStatus_CUSTOMER_STATUS_ACTIVE, row.GetStatus())

	_, err = client.ResolveCustomerByMobile(t.Context(), &customerv1.ResolveCustomerByMobileRequest{MobileNumber: "+989120000002"})
	st := status.Convert(err)
	require.Equal(t, codes.Unavailable, st.Code())
	require.Equal(t, "synthetic unavailable", st.Message())
	require.Len(t, st.Details(), 1)
	detail, ok := st.Details()[0].(*errdetails.ErrorInfo)
	require.True(t, ok)
	require.Equal(t, "FIXTURE_OUTAGE", detail.GetReason())

	_, err = client.ResolveCustomerByMobile(t.Context(), &customerv1.ResolveCustomerByMobileRequest{MobileNumber: "not-in-fixture"})
	require.Equal(t, codes.NotFound, status.Code(err))

	get, err := client.GetCustomer(t.Context(), &customerv1.GetCustomerRequest{CustomerId: "ignored-by-fallback"})
	require.NoError(t, err)
	require.Equal(t, "synthetic", get.GetCustomerId())
}

func TestFixtureRejectsInvalidOrIncompleteContracts(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"unknown envelope":        strings.Replace(customerFixture, "version: 1", "version: 1\nextra: true", 1),
		"wrong service":           strings.Replace(customerFixture, "CustomerReferenceService", "UnknownService", 1),
		"wrong version":           strings.Replace(customerFixture, "version: 1", "version: 2", 1),
		"wrong method":            strings.Replace(customerFixture, "GetCustomer", "OtherMethod", 1),
		"wrong field":             strings.Replace(customerFixture, "mobileNumber:", "other_field:", 1),
		"wrong type":              strings.Replace(customerFixture, `mobileNumber: "+989120000001"`, "mobileNumber: true", 1),
		"duplicate field":         strings.Replace(customerFixture, `mobileNumber: "+989120000001"`, `mobileNumber: a, mobileNumber: a`, 1),
		"alias field duplication": strings.Replace(customerFixture, `mobileNumber: "+989120000001"`, `mobileNumber: a, mobile_number: a`, 1),
		"null ordinary scalar":    strings.Replace(customerFixture, `mobileNumber: "+989120000001"`, "mobileNumber: null", 1),
		"unknown enum":            strings.Replace(customerFixture, "CUSTOMER_STATUS_ACTIVE", "CUSTOMER_STATUS_MISSING", 1),
		"unknown numeric enum":    strings.Replace(customerFixture, "CUSTOMER_STATUS_ACTIVE", "888", 1),
		"no otherwise":            strings.ReplaceAll(customerFixture, "otherwise:", "unexpected:"),
		"ambiguous":               strings.Replace(customerFixture, "+989120000002", "+989120000001", 1),
		"error code OK":           strings.Replace(customerFixture, "UNAVAILABLE", "OK", 1),
		"wrong error type":        strings.Replace(customerFixture, "google.rpc.ErrorInfo", "google.rpc.UnknownDetail", 1),
		"two actions":             strings.Replace(customerFixture, "code: UNAVAILABLE", "code: UNAVAILABLE\n              simulate: unknown", 1),
		"two documents":           customerFixture + "\n---\nversion: 1\n",
	}
	for name, fixture := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := Parse(strings.NewReader(fixture), customerService)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "+989120000001")
		})
	}
}

func TestResponsesArePrivateAndCancellationRespected(t *testing.T) {
	t.Parallel()

	conn, err := Parse(strings.NewReader(customerFixture), customerService)
	require.NoError(t, err)
	client := customerv1.NewCustomerReferenceServiceClient(conn)

	var checked int

	err = conn.ValidateResponses(func(method string, response proto.Message) error {
		require.Contains(t, []string{
			customerv1.CustomerReferenceService_GetCustomer_FullMethodName,
			customerv1.CustomerReferenceService_ResolveCustomerByMobile_FullMethodName,
		}, method)

		checked++
		msg := response.ProtoReflect()
		msg.Clear(msg.Descriptor().Fields().ByName("customer_id"))

		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, checked)

	var group sync.WaitGroup

	for range 32 {
		group.Go(func() {
			got, err := client.GetCustomer(t.Context(), &customerv1.GetCustomerRequest{})
			if err != nil || got.GetCustomerId() != "synthetic" {
				t.Errorf("isolated read failed: %v", err)

				return
			}

			got.CustomerId = "changed"
		})
	}

	group.Wait()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.GetCustomer(ctx, &customerv1.GetCustomerRequest{})
	require.Equal(t, codes.Canceled, status.Code(err))

	err = conn.Invoke(t.Context(), customerv1.CustomerReferenceService_GetCustomer_FullMethodName,
		&customerv1.ResolveCustomerByMobileRequest{}, &customerv1.GetCustomerResponse{})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	err = conn.Invoke(t.Context(), "/missing.Service/Method",
		&customerv1.GetCustomerRequest{}, &customerv1.GetCustomerResponse{})
	require.Equal(t, codes.Unimplemented, status.Code(err))
}

func TestSimulationIsExplicitAndMustUseAdapterState(t *testing.T) {
	t.Parallel()

	method := customerv1.CustomerReferenceService_ResolveCustomerByMobile_FullMethodName
	outcomes := map[string][]string{method: {"pending"}}
	cfg := strings.Replace(customerFixture,
		"response: {customer_id: synthetic, status: CUSTOMER_STATUS_ACTIVE}",
		"simulate: {outcome: pending}", 1)
	request := &customerv1.ResolveCustomerByMobileRequest{MobileNumber: "+989120000001"}

	_, err := Parse(strings.NewReader(cfg), customerService)
	require.ErrorContains(t, err, "unsupported simulation outcome")

	_, err = ParseWithSimulation(strings.NewReader(customerFixture), outcomes, customerService)
	require.ErrorContains(t, err, "static response not allowed")

	conn, err := ParseWithSimulation(strings.NewReader(cfg), outcomes, customerService)
	require.NoError(t, err)
	outcome, err := conn.Simulate(t.Context(), method, request)
	require.NoError(t, err)
	require.Equal(t, "pending", outcome)

	_, err = conn.Simulate(t.Context(), method,
		&customerv1.ResolveCustomerByMobileRequest{MobileNumber: "+989120000002"})
	require.Equal(t, codes.Unavailable, status.Code(err))

	_, err = customerv1.NewCustomerReferenceServiceClient(conn).ResolveCustomerByMobile(t.Context(), request)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	err = conn.ValidateResponses(func(name string, response proto.Message) error {
		const op = "fakereply.TestSimulationIsExplicitAndMustUseAdapterState"

		require.Equal(t, customerv1.CustomerReferenceService_GetCustomer_FullMethodName, name)

		if response == nil {
			t.Fatal("response not delivered")
		}

		return fmt.Errorf("%s: validator rejection", op)
	})
	require.ErrorContains(t, err, "validator rejection")
}

func TestReservedStatefulMethodCanAllowOnlyErrors(t *testing.T) {
	t.Parallel()

	const rpc = customerv1.CustomerReferenceService_GetCustomer_FullMethodName

	allowed := map[string][]string{rpc: {}}
	_, err := ParseWithSimulation(strings.NewReader(customerFixture), allowed, customerService)
	require.ErrorContains(t, err, "static response not allowed")

	cfg := strings.Replace(customerFixture,
		"GetCustomer:\n        otherwise:\n          response: {customer_id: synthetic, status: CUSTOMER_STATUS_ACTIVE}",
		"GetCustomer:\n        otherwise:\n          error: {code: UNIMPLEMENTED}", 1)
	conn, err := ParseWithSimulation(strings.NewReader(cfg), allowed, customerService)
	require.NoError(t, err)
	_, err = conn.Simulate(t.Context(), rpc, &customerv1.GetCustomerRequest{})
	require.Equal(t, codes.Unimplemented, status.Code(err))
}
