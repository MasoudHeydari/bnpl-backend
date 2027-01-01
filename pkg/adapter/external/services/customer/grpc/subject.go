package grpc

import (
	"context"
	"fmt"

	customerv1 "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
)

const circuitResolveCustomerBySubject = "external.customer.resolve_customer_by_subject"

var _ extcustomer.SubjectResolver = (*Client)(nil)

// ResolveBySubject reads current Customer evidence for the authenticated subject.
func (c *Client) ResolveBySubject(
	ctx context.Context,
	input extcustomer.ResolveBySubjectInput,
) (extcustomer.ResolveBySubjectOutput, error) {
	const op = "grpc.Client.ResolveBySubject"

	if input.SubjectID.IsZero() {
		return extcustomer.ResolveBySubjectOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: subject id is required", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcustomer.ResolveBySubjectOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &customerv1.ResolveCustomerBySubjectRequest{SubjectId: input.SubjectID.String()}
	var response *customerv1.ResolveCustomerBySubjectResponse

	err = c.breaker.Execute(callCtx, circuitResolveCustomerBySubject, func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.ResolveCustomerBySubject(ctx, request)

		return callErr
	})
	if err != nil {
		return extcustomer.ResolveBySubjectOutput{}, mapCustomerDependencyError(c.logger, op, err)
	}

	return toSubjectReference(response)
}

func toSubjectReference(response *customerv1.ResolveCustomerBySubjectResponse) (extcustomer.ResolveBySubjectOutput, error) {
	const op = "grpc.toSubjectReference"

	if response == nil {
		return extcustomer.ResolveBySubjectOutput{}, cerr.InternalError(fmt.Errorf("%s: nil response: %w", op, extcustomer.ErrInvalidSubjectReference))
	}

	ref, err := toCustomerReference(&customerv1.ResolveCustomerByMobileResponse{
		CustomerId: response.GetCustomerId(),
		Status:     response.GetStatus(),
	})
	if err != nil {
		// Do not return parsing errors containing external data.
		return extcustomer.ResolveBySubjectOutput{}, cerr.InternalError(fmt.Errorf("%s: invalid customer id or status: %w", op, extcustomer.ErrInvalidSubjectReference))
	}

	out := extcustomer.ResolveBySubjectOutput{ExternalCustomerID: ref.ExternalCustomerID, Status: ref.Status}
	if response.NationalCode == nil {
		return out, nil
	}

	code := *response.NationalCode
	if ref.Status != extcustomer.ActiveStatus || len(code) != 10 {
		return extcustomer.ResolveBySubjectOutput{}, cerr.InternalError(fmt.Errorf("%s: invalid verified evidence: %w", op, extcustomer.ErrInvalidSubjectReference))
	}

	for i := range len(code) {
		if code[i] < '0' || code[i] > '9' {
			return extcustomer.ResolveBySubjectOutput{}, cerr.InternalError(fmt.Errorf("%s: invalid verified evidence: %w", op, extcustomer.ErrInvalidSubjectReference))
		}
	}

	out.NationalCode = &code

	return out, nil
}
