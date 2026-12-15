//go:build development

package fake

import (
	pb "github.com/parstis/bnpl-backend/gen/proto/identity/organization/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg/grpc"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
)

// New loads only the declared service contract before constructing its normal adapter.
func New(path string) (*adaptergrpc.Client, error) {
	descriptor := pb.File_identity_organization_v1_organization_proto.Services().ByName("OrganizationService")
	conn, err := fakereply.Load(path, descriptor)
	if err != nil {
		return nil, err
	}

	if err := conn.ValidateResponses(adaptergrpc.ValidateFakeResponse); err != nil {
		return nil, err
	}

	return adaptergrpc.New(conn, 0, breakernoop.New(), lognoop.New())
}
