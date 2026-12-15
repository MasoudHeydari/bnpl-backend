//go:build e2e || legacy_e2e

package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	customerv1 "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// fixtureCustomerNamespace preserves the existing test IDs of the noop resolver.
var fixtureCustomerNamespace = uuid.MustParse("6f0c3a56-8d52-4c43-9d51-1f3b3e0a7c10")

// This loopback fake preserves the existing deterministic IDs used by the
// E2E fixtures but returns the complete CRS identity required by BNPL credit.
type e2eCreditCRS struct {
	customerv1.UnimplementedCustomerReferenceServiceServer
}

func (e2eCreditCRS) ResolveCustomerByMobile(
	ctx context.Context,
	request *customerv1.ResolveCustomerByMobileRequest,
) (*customerv1.ResolveCustomerByMobileResponse, error) {
	correlation := metadata.ValueFromIncomingContext(ctx, "x-correlation-id")
	if len(correlation) != 1 || correlation[0] == "" || request.GetMobileNumber() == "" {
		return nil, status.Error(codes.InvalidArgument, "correlation and mobile are required")
	}

	id := model.ExternalCustomerID(uuid.NewSHA1(fixtureCustomerNamespace, []byte(request.GetMobileNumber())))
	return &customerv1.ResolveCustomerByMobileResponse{
		CustomerId:   id.String(),
		Status:       customerv1.CustomerStatus_CUSTOMER_STATUS_ACTIVE,
		NationalCode: fixtureNationalCode(id),
	}, nil
}

// Only tests register subjects in this loopback fixture. Browser requests do
// not define the account or national-code mapping.
type creditFixtureReference struct {
	customer model.ExternalCustomerID
	code     string
}

var creditFixtureSubjects sync.Map

func storeCreditFixtureSubject(subject model.SubjectID, customer model.ExternalCustomerID, code string) {
	creditFixtureSubjects.Store(subject.String(), creditFixtureReference{customer: customer, code: code})
}

func (e2eCreditCRS) ResolveCustomerBySubject(
	ctx context.Context,
	request *customerv1.ResolveCustomerBySubjectRequest,
) (*customerv1.ResolveCustomerBySubjectResponse, error) {
	correlation := metadata.ValueFromIncomingContext(ctx, "x-correlation-id")
	if len(correlation) != 1 || correlation[0] == "" || request.GetSubjectId() == "" {
		return nil, status.Error(codes.InvalidArgument, "correlation and subject are required")
	}

	customer, ok := creditFixtureSubjects.Load(request.GetSubjectId())
	if !ok {
		return nil, status.Error(codes.NotFound, "unknown synthetic subject")
	}

	ref := customer.(creditFixtureReference)

	return &customerv1.ResolveCustomerBySubjectResponse{
		CustomerId: ref.customer.String(), Status: customerv1.CustomerStatus_CUSTOMER_STATUS_ACTIVE, NationalCode: &ref.code,
	}, nil
}

func startE2ECreditCRS() (string, func() error, error) {
	const op = "e2e.startE2ECreditCRS"

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("%s: bind local fixture: %w", op, err)
	}

	server := grpc.NewServer()
	customerv1.RegisterCustomerReferenceServiceServer(server, e2eCreditCRS{})
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(listener)
	}()

	return listener.Addr().String(), func() error {
		server.Stop()
		err := <-done
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			return fmt.Errorf("%s: serve local fixture: %w", op, err)
		}

		return nil
	}, nil
}
