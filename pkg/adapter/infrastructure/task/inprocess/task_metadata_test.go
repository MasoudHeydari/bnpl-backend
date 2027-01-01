package inprocess_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errorreportingnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/errorreporting/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	taskinprocess "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/inprocess"
	"github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// Dispatch follows the same executionContext path used by live runtime callers.
func TestDispatchPreservesContextIdentifiersAndDeadline(t *testing.T) {
	runtime, err := taskinprocess.New(taskinprocess.Config{}, lognoop.New(), errorreportingnoop.New())
	require.NoError(t, err)

	started := make(chan struct{}, 1)
	observed := make(chan context.Context, 1)
	require.NoError(t, runtime.Register(task.Task{
		Name:    "runtime-start-probe",
		Enabled: true,
		Handler: "start-probe",
		Trigger: task.Trigger{Type: task.TriggerInterval, Interval: time.Hour, RunOnStart: true},
		Job: func(context.Context) error {
			started <- struct{}{}
			return nil
		},
	}))
	require.NoError(t, runtime.Register(task.Task{
		Name:    "manual-dispatch-probe",
		Enabled: true,
		Handler: "dispatch-probe",
		Trigger: task.Trigger{Type: task.TriggerManual},
		Job: func(ctx context.Context) error {
			observed <- ctx
			<-ctx.Done()
			return ctx.Err()
		},
	}))

	root, cancelRoot := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runtime.Start(root) }()
	t.Cleanup(func() {
		cancelRoot()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("runtime did not stop")
		}
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not start")
	}

	caller := trace.WithCorrelationID(context.Background(), "existing-correlation")
	caller = trace.WithTraceID(caller, "existing-trace")
	caller = trace.WithRequestID(caller, "existing-request")
	caller, cancelCaller := context.WithTimeout(caller, time.Minute)
	defer cancelCaller()
	deadline, _ := caller.Deadline()
	require.NoError(t, runtime.Dispatch(caller, task.Command{Handler: "dispatch-probe"}))

	select {
	case ctx := <-observed:
		// Non-fatal checks expose every baseline loss in one execution.
		require.Equal(t, "existing-correlation", trace.CorrelationID(ctx))
		require.Equal(t, "existing-trace", trace.ID(ctx))
		require.Equal(t, "existing-request", trace.RequestID(ctx))
		actualDeadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.True(t, actualDeadline.Equal(deadline))
		cancelRoot()
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("runtime cancellation did not reach dispatch")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("registered job did not execute")
	}
}
