package temporal

import (
	"context"
	"fmt"
	"strings"

	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"

	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// The optional header preserves caller tracing for durable manual dispatch.
// Older workflow histories and scheduled runs may have no header; the normal
// registered job boundary then generates fresh identifiers at execution time.
const taskTraceHeader = "bnpl-task-trace-identifiers-v1"

type taskTraceContextKey struct{}

type taskTraceIdentifiers struct {
	Trace       string `json:"trace_id,omitempty"`
	Request     string `json:"request_id,omitempty"`
	Correlation string `json:"correlation_id,omitempty"`
}

type taskTracePropagator struct{}

var _ workflow.ContextPropagator = taskTracePropagator{}

func (taskTracePropagator) Inject(ctx context.Context, writer workflow.HeaderWriter) error {
	return writeTaskTrace(writer, taskTraceIdentifiers{
		Trace:       trace.ID(ctx),
		Request:     trace.RequestID(ctx),
		Correlation: trace.CorrelationID(ctx),
	})
}

func (taskTracePropagator) Extract(ctx context.Context, reader workflow.HeaderReader) (context.Context, error) {
	ids, err := readTaskTrace(reader)
	if err != nil {
		return ctx, err
	}

	if strings.TrimSpace(trace.ID(ctx)) == "" && strings.TrimSpace(ids.Trace) != "" {
		ctx = trace.WithTraceID(ctx, ids.Trace)
	}

	if strings.TrimSpace(trace.RequestID(ctx)) == "" && strings.TrimSpace(ids.Request) != "" {
		ctx = trace.WithRequestID(ctx, ids.Request)
	}

	if strings.TrimSpace(trace.CorrelationID(ctx)) == "" && strings.TrimSpace(ids.Correlation) != "" {
		ctx = trace.WithCorrelationID(ctx, ids.Correlation)
	}

	return ctx, nil
}

func (taskTracePropagator) InjectFromWorkflow(ctx workflow.Context, writer workflow.HeaderWriter) error {
	ids, _ := ctx.Value(taskTraceContextKey{}).(taskTraceIdentifiers)
	return writeTaskTrace(writer, ids)
}

func (taskTracePropagator) ExtractToWorkflow(ctx workflow.Context, reader workflow.HeaderReader) (workflow.Context, error) {
	ids, err := readTaskTrace(reader)
	if err != nil {
		return ctx, err
	}

	return workflow.WithValue(ctx, taskTraceContextKey{}, ids), nil
}

func writeTaskTrace(writer workflow.HeaderWriter, ids taskTraceIdentifiers) error {
	const op = "temporal.writeTaskTrace"

	if strings.TrimSpace(ids.Trace) == "" &&
		strings.TrimSpace(ids.Request) == "" &&
		strings.TrimSpace(ids.Correlation) == "" {
		return nil
	}

	payload, err := converter.GetDefaultDataConverter().ToPayload(ids)
	if err != nil {
		return fmt.Errorf("%s: encode tracing header: %w", op, err)
	}

	writer.Set(taskTraceHeader, payload)
	return nil
}

func readTaskTrace(reader workflow.HeaderReader) (taskTraceIdentifiers, error) {
	const op = "temporal.readTaskTrace"

	payload, ok := reader.Get(taskTraceHeader)
	if !ok {
		return taskTraceIdentifiers{}, nil
	}

	var ids taskTraceIdentifiers
	if err := converter.GetDefaultDataConverter().FromPayload(payload, &ids); err != nil {
		return taskTraceIdentifiers{}, fmt.Errorf("%s: decode tracing header: %w", op, err)
	}

	return ids, nil
}
