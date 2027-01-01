package identityorg

// Provider identifies an Identity organization client implementation.
type Provider string

const (
	// FakeProvider reads explicit local fixtures in development and tests.
	FakeProvider Provider = "fake"

	// NoopProvider never fabricates an organization; it fails closed.
	NoopProvider Provider = "noop"

	// GRPCProvider uses the private mTLS Identity Organization gRPC contract.
	GRPCProvider Provider = "grpc"
)
