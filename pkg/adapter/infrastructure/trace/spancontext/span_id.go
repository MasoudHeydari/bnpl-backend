package spancontext

import (
	"context"

	oteltrace "go.opentelemetry.io/otel/trace"
)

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
