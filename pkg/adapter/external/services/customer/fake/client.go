//go:build development

package fake

import (
	pb "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/customer/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
)

// New loads only the declared service contract before constructing its normal adapter.
func New(path string) (*adaptergrpc.Client, error) {
	descriptor := pb.File_customer_reference_v1_customer_proto.Services().ByName("CustomerReferenceService")
	conn, err := fakereply.Load(path, descriptor)
	if err != nil {
		return nil, err
	}

	if err := conn.ValidateResponses(adaptergrpc.ValidateFakeResponse); err != nil {
		return nil, err
	}

	return adaptergrpc.New(conn, 0, breakernoop.New(), lognoop.New())
}
