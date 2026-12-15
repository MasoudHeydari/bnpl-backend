package merchant

// Provider identifies the transport implementation.
type Provider string

const (
	// FakeProvider enables explicit development-only simulation.
	FakeProvider Provider = "fake"

	// NoopProvider disables the remote integration without fabricating results.
	NoopProvider Provider = "noop"
	// GRPCProvider selects the private mTLS gRPC contract.
	GRPCProvider Provider = "grpc"
)
