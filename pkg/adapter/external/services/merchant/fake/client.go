//go:build development

package fake

import (
	"time"

	pb "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/grpc"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
)

// Client exposes both separately authorized Merchant contracts to local fixtures.
type Client struct {
	*adaptergrpc.ReferenceClient
	*adaptergrpc.LegalReferenceClient
}

// New loads both services and shares the normal gRPC request and response adapters.
func New(path string) (*Client, error) {
	reference := pb.File_parstis_merchant_reference_v1_merchant_reference_proto.Services().ByName("MerchantReferenceService")
	legal := pb.File_parstis_merchant_reference_v1_merchant_legal_reference_proto.Services().ByName("MerchantLegalReferenceService")
	conn, err := fakereply.Load(path, reference, legal)
	if err != nil {
		return nil, err
	}

	if err := conn.ValidateResponses(adaptergrpc.ValidateFakeResponse); err != nil {
		return nil, err
	}

	const timeout = 5 * time.Second
	referenceClient, err := adaptergrpc.NewReferenceClient(conn, timeout, breakernoop.New())
	if err != nil {
		return nil, err
	}

	legalClient, err := adaptergrpc.NewLegalReferenceClient(conn, timeout, breakernoop.New())
	if err != nil {
		return nil, err
	}

	return &Client{ReferenceClient: referenceClient, LegalReferenceClient: legalClient}, nil
}
