package checkoutpayment

// Provider identifies a Financial Core checkout payment client implementation.
type Provider string

const (
	// FakeProvider enables explicit development-only simulation.
	FakeProvider Provider = "fake"

	// GRPCProvider uses Financial Core over gRPC.
	GRPCProvider Provider = "grpc"

	// NoopProvider disables checkout payment without simulating financial results.
	NoopProvider Provider = "noop"
)
