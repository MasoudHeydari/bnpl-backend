package temporal

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

type taskTraceTestHeader map[string]*commonpb.Payload

func (h taskTraceTestHeader) Set(key string, value *commonpb.Payload) {
	h[key] = value
}

// Use the real SDK workflow/activity harness: the runtime's actual generic
// workflow invokes the registered activity with the caller's extracted values.
func TestTaskTracePropagatorWorkflowActivity(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  taskTraceIdentifiers
	}{
		{
			name: "manual dispatch",
			ids: taskTraceIdentifiers{
				Trace:       "caller-trace",
				Request:     "caller-request",
				Correlation: "caller-correlation",
			},
		},
		{
			name: "scheduled run without header",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := trace.WithTraceID(context.Background(), tc.ids.Trace)
			ctx = trace.WithRequestID(ctx, tc.ids.Request)
			ctx = trace.WithCorrelationID(ctx, tc.ids.Correlation)
			header := make(taskTraceTestHeader)
			propagator := taskTracePropagator{}
			require.NoError(t, propagator.Inject(ctx, header))

			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.SetContextPropagators([]workflow.ContextPropagator{propagator})
			env.SetHeader(&commonpb.Header{Fields: header})
			env.RegisterActivityWithOptions(func(ctx context.Context) error {
				got := taskTraceIdentifiers{
					Trace:       trace.ID(ctx),
					Request:     trace.RequestID(ctx),
					Correlation: trace.CorrelationID(ctx),
				}
				if got != tc.ids {
					return fmt.Errorf("activity tracing identifiers = %+v, want %+v", got, tc.ids)
				}

				return nil
			}, activity.RegisterOptions{Name: activityName("metadata-probe")})
			env.ExecuteWorkflow(runTaskWorkflow, workflowInput{
				Handler:                     "metadata-probe",
				ActivityStartToCloseTimeout: time.Second,
			})
			require.True(t, env.IsWorkflowCompleted())
			require.NoError(t, env.GetWorkflowError())
		})
	}
}
