package otel

import (
	"context"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/stats"
)

// GRPCDialOptions injects the same process-owned provider and W3C propagator.
// Metrics are kept on the existing metrics adapter, not exported by OTel.
func (p *Provider) GRPCDialOptions() []grpc.DialOption {
	handler := otelgrpc.NewClientHandler(
		otelgrpc.WithTracerProvider(p.sdk),
		otelgrpc.WithPropagators(p.propagator),
		otelgrpc.WithMeterProvider(metricnoop.NewMeterProvider()),
	)
	return []grpc.DialOption{grpc.WithStatsHandler(synchronousRPC{next: handler})}
}

// synchronousRPC prevents startup probes and asynchronous jobs from creating
// a second independent trace beside their existing audit correlation IDs.
// A real HTTP server span (including unsampled spans) activates instrumentation.
type synchronousRPC struct{ next stats.Handler }
type instrumentedRPC struct{}

func (h synchronousRPC) TagRPC(ctx context.Context, info *stats.RPCTagInfo) context.Context {
	if !hasSpan(ctx) {
		return ctx
	}
	return context.WithValue(h.next.TagRPC(ctx, info), instrumentedRPC{}, true)
}
func (h synchronousRPC) HandleRPC(ctx context.Context, s stats.RPCStats) {
	if ctx.Value(instrumentedRPC{}) == true {
		h.next.HandleRPC(ctx, s)
	}
}
func (h synchronousRPC) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}
func (h synchronousRPC) HandleConn(context.Context, stats.ConnStats) {}
