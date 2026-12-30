package trace

import (
	"context"
	"strings"
)

// IDGenerator generates opaque unique identifiers for tracing.
// Implementations may use ULID, UUID, XID, or another strategy. Callers must
// treat generated values as opaque strings and must not rely on their format.
type IDGenerator interface {
	// Generate returns a new opaque unique identifier.
	Generate() string
}

// Provider supplies tracing identifiers needed at transport and use-case boundaries.
// Keeping this as a core contract allows adapters to provide infrastructure
// implementations while application code depends only on this interface.
type Provider interface {
	// IDGenerator provides the shared opaque ID generation strategy.
	IDGenerator

	// NewTraceID returns a new distributed-trace identifier.
	NewTraceID() string

	// NewRequestID returns a new per-request identifier.
	NewRequestID() string

	// NewCorrelationID returns a new cross-service correlation identifier.
	NewCorrelationID() string
}

type (
	traceIDKey             struct{}
	requestIDKey           struct{}
	correlationIDKey       struct{}
	workerCorrelationIDKey struct{}
)

// WithTraceID returns a child context containing traceID.
func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, traceIDKey{}, traceID)
}

// ID returns the trace ID stored in ctx.
func ID(ctx context.Context) string {
	traceID, ok := ctx.Value(traceIDKey{}).(string)
	if !ok {
		return ""
	}

	return traceID
}

// WithRequestID returns a child context containing requestID.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

// RequestID returns the request ID stored in ctx.
func RequestID(ctx context.Context) string {
	requestID, ok := ctx.Value(requestIDKey{}).(string)
	if !ok {
		return ""
	}

	return requestID
}

// WithCorrelationID returns a child context containing correlationID.
func WithCorrelationID(ctx context.Context, correlationID string) context.Context {
	ctx = context.WithValue(ctx, correlationIDKey{}, correlationID)
	if ctx.Value(workerCorrelationIDKey{}) != nil {
		// An explicit setter owns the resulting correlation even when it
		// happens to reuse the generated fallback's string.
		ctx = context.WithValue(ctx, workerCorrelationIDKey{}, "")
	}

	return ctx
}

// CorrelationID returns the correlation ID stored in ctx.
func CorrelationID(ctx context.Context) string {
	correlationID, ok := ctx.Value(correlationIDKey{}).(string)
	if !ok {
		return ""
	}

	return correlationID
}

// EnsureIdentifiers guarantees trace, request, and correlation IDs on ctx.
//
// Missing or whitespace-only values are generated via provider. Use this for
// non-HTTP entry points (CLI, one-shot jobs) before outbound gRPC that requires
// x-correlation-id metadata. HTTP requests should rely on TraceID middleware.
func EnsureIdentifiers(ctx context.Context, provider Provider) context.Context {
	if provider == nil {
		return ctx
	}

	if strings.TrimSpace(ID(ctx)) == "" {
		ctx = WithTraceID(ctx, provider.NewTraceID())
	}

	if strings.TrimSpace(RequestID(ctx)) == "" {
		ctx = WithRequestID(ctx, provider.NewRequestID())
	}

	if strings.TrimSpace(CorrelationID(ctx)) == "" {
		ctx = WithCorrelationID(ctx, provider.NewCorrelationID())
	}

	return ctx
}

// EnsureWorkerIdentifiers guarantees execution-scoped identifiers and marks
// only a generated worker correlation as a fallback. An existing caller or
// event correlation is preserved and must not be replaced by a job.
func EnsureWorkerIdentifiers(ctx context.Context, provider Provider) context.Context {
	missingCorrelation := strings.TrimSpace(CorrelationID(ctx)) == ""
	ctx = EnsureIdentifiers(ctx, provider)
	if missingCorrelation && strings.TrimSpace(CorrelationID(ctx)) != "" {
		ctx = context.WithValue(ctx, workerCorrelationIDKey{}, CorrelationID(ctx))
	}

	return ctx
}

// IsWorkerGeneratedCorrelationID reports whether the current correlation is
// the generated execution fallback. A durable operation can replace that
// fallback with its original correlation without overriding caller metadata.
func IsWorkerGeneratedCorrelationID(ctx context.Context) bool {
	generated, ok := ctx.Value(workerCorrelationIDKey{}).(string)
	return ok && generated != "" && generated == CorrelationID(ctx)
}
