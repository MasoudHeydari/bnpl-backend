package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	taskinprocess "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/inprocess"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// The provider is constructed by Bootstrap; the real Registry and scheduler
// deliver ordinary process contexts to the actual outbox use case. The Pool
// double isolates the test from any database or message broker.
func TestRegisterTasksProvidesIdentifiersForIndependentWorkerRuns(t *testing.T) {
	cfg := noopTestConfig()
	cfg.Infrastructure.Task.Scheduled.OutboxPublisher = config.TaskDefinition{
		Enabled: true,
		Handler: "outbox_publisher",
		Trigger: config.TaskTrigger{
			Type:       task.TriggerInterval,
			Interval:   "25ms",
			RunOnStart: true,
		},
	}
	app := testAppWithInfrastructure(t, cfg)
	runtime, err := taskinprocess.New(taskinprocess.Config{}, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)
	app.Infrastructure.Task = runtime
	app.UseCases, err = app.NewUseCases()
	require.NoError(t, err)

	type identifiers struct{ trace, request, correlation string }
	observations := make(chan identifiers, 16)
	pool, ok := app.Pool.(*mock.Pool)
	require.True(t, ok)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, _ repo.ConnHandler) error {
			select {
			case observations <- identifiers{trace.ID(ctx), trace.RequestID(ctx), trace.CorrelationID(ctx)}:
			default:
			}
			return errors.New("stop at isolated pool boundary")
		}).Maybe()

	require.NoError(t, app.RegisterTasks())
	root, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runtime.Start(root) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("runtime did not stop")
		}
	})

	next := func() identifiers {
		t.Helper()
		select {
		case ids := <-observations:
			return ids
		case <-time.After(5 * time.Second):
			t.Fatal("registered outbox job never reached the pool")
			return identifiers{}
		}
	}
	first, second := next(), next()
	require.NotEmpty(t, first.trace)
	require.NotEmpty(t, first.request)
	require.NotEmpty(t, first.correlation)
	require.NotEmpty(t, second.trace)
	require.NotEmpty(t, second.request)
	require.NotEmpty(t, second.correlation)
	require.NotEqual(t, first.trace, second.trace)
	require.NotEqual(t, first.request, second.request)
	require.NotEqual(t, first.correlation, second.correlation)
}
