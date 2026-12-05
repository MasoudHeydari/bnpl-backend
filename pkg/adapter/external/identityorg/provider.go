package identityorg

// Provider identifies an Identity organization client implementation.
type Provider string

const (
	// NoopProvider never fabricates an organization; it fails closed.
	NoopProvider Provider = "noop"

	// GRPCProvider uses the private mTLS Identity Organization gRPC contract.
	GRPCProvider Provider = "grpc"
)
