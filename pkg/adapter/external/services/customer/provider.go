package customer

// Provider identifies a Customer Reference Service client implementation.
type Provider string

const (
	// FakeProvider reads explicit local fixtures in development and tests.
	FakeProvider Provider = "fake"

	// GRPCProvider uses the Customer Reference Service over gRPC.
	GRPCProvider Provider = "grpc"

	// NoopProvider fails closed without resolving a customer.
	NoopProvider Provider = "noop"
)
