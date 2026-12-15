//go:build development

package grpc

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	pb "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
)

// ValidateFakeResponse enforces the same response semantics in fixtures as on the wire.
func ValidateFakeResponse(method string, response proto.Message) error {
	const op = "grpc.ValidateFakeResponse"

	wire, err := proto.Marshal(response)
	if err != nil {
		return fmt.Errorf("%s: invalid reply", op)
	}

	var reference pb.ResolveCustomerByMobileResponse
	switch method {
	case pb.CustomerReferenceService_ResolveCustomerByMobile_FullMethodName:
		if err := proto.Unmarshal(wire, &reference); err != nil {
			return fmt.Errorf("%s: invalid reference", op)
		}

	case pb.CustomerReferenceService_ResolveCustomerBySubject_FullMethodName:
		var subject pb.ResolveCustomerBySubjectResponse
		err := proto.Unmarshal(wire, &subject)
		if err != nil {
			return fmt.Errorf("%s: invalid subject reply", op)
		}

		_, err = toSubjectReference(&subject)

		return err

	case pb.CustomerReferenceService_GetNotificationContact_FullMethodName:
		var contact pb.GetNotificationContactResponse
		err := proto.Unmarshal(wire, &contact)
		if err != nil {
			return fmt.Errorf("%s: invalid notification contact reply", op)
		}

		reference.CustomerId = contact.GetCustomerId()
		reference.Status = pb.CustomerStatus_CUSTOMER_STATUS_ACTIVE

	case pb.CustomerReferenceService_GetCustomer_FullMethodName:
		var lookup pb.GetCustomerResponse
		if err := proto.Unmarshal(wire, &lookup); err != nil {
			return fmt.Errorf("%s: invalid lookup", op)
		}

		reference.CustomerId = lookup.GetCustomerId()
		reference.Status = lookup.GetStatus()

	default:
		return fmt.Errorf("%s: unclassified response", op)
	}

	if _, err := toCustomerReference(&reference); err != nil {
		return fmt.Errorf("%s: invalid customer reference", op)
	}

	return nil
}
