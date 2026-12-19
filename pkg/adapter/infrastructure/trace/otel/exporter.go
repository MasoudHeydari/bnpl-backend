package otel

import (
	"context"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// safeExporter removes free-form status descriptions before they leave the
// process. In particular gRPC status messages may contain customer/payment
// details supplied by another service. Preserve status codes and attributes.
// The wrapper neither changes the span identity nor makes business I/O.
type safeExporter struct{ sdktrace.SpanExporter }

type safeSpan struct{ sdktrace.ReadOnlySpan }

func (s safeSpan) Status() sdktrace.Status {
	status := s.ReadOnlySpan.Status()
	status.Description = ""
	return status
}

func (e safeExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	safe := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, span := range spans {
		safe[i] = safeSpan{ReadOnlySpan: span}
	}
	return e.SpanExporter.ExportSpans(ctx, safe)
}
