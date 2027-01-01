//go:build development

package grpc

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	pb "github.com/parstis/bnpl-backend/gen/proto/identity/organization/v1"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ValidateFakeResponse enforces the organization mapper's startup invariants.
func ValidateFakeResponse(method string, response proto.Message) error {
	const op = "grpc.ValidateFakeResponse"

	if method != pb.OrganizationService_GetOrganization_FullMethodName {
		return fmt.Errorf("%s: unclassified organization reply", op)
	}

	wire, err := proto.Marshal(response)
	if err != nil {
		return fmt.Errorf("%s: invalid reply", op)
	}

	var org pb.GetOrganizationResponse
	if err := proto.Unmarshal(wire, &org); err != nil {
		return fmt.Errorf("%s: invalid organization reference", op)
	}

	id, err := model.ParseExternalOrganizationID(org.GetOrganizationId())
	if err != nil || id.IsZero() {
		return fmt.Errorf("%s: invalid organization identity", op)
	}

	if _, err := toOrganizationRef(op, &org, id); err != nil {
		return fmt.Errorf("%s: invalid organization reference", op)
	}

	return nil
}
