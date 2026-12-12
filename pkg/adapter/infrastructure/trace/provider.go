// Package trace defines adapter-level tracing selection and instrumentation hooks.
package trace

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	oteltrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"

	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

// Provider selects the tracing adapter; it does not select business ID generation.
type Provider string

const (
	NoopProvider Provider = "noop"
	ULIDProvider Provider = "ulid"
	OTELProvider Provider = "otel"
)

// Instrumentation is an adapter-only capability of a span-producing provider.
// Legacy and noop providers do not install instrumentation or export spans.
type Instrumentation interface {
	HTTPMiddleware() gin.HandlerFunc
	GRPCDialOptions() []grpc.DialOption
	WrapHTTPTransport(http.RoundTripper) http.RoundTripper
	Close() error
}

// RequestTraceID selects the authoritative request ID for tracing. A provider
// may override legacy header reuse (e.g. OTel uses only the active span).
func RequestTraceID(provider coretrace.Provider, ctx context.Context, incoming string) string {
	if p, ok := provider.(interface {
		RequestTraceID(context.Context, string) string
	}); ok {
		return p.RequestTraceID(ctx, incoming)
	}
	if incoming != "" {
		return incoming
	}
	return provider.NewTraceID()
}

// GRPCDialOptions returns process-owned instrumentation options, if enabled.
func GRPCDialOptions(provider coretrace.Provider) []grpc.DialOption {
	if p, ok := provider.(Instrumentation); ok {
		return p.GRPCDialOptions()
	}
	return nil
}

// SpanID returns the current real span ID, never a separately generated ID.
func SpanID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.SpanID().String()
}
