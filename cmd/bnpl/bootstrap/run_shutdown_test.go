package bootstrap

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterhealth "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/health"
	messagingconsumers "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers"
	adaptermetrics "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/task"
)

type lifetimeTask struct {
	task.Runtime
	stopped chan struct{}
}

func (runtime lifetimeTask) Start(ctx context.Context) error {
	defer close(runtime.stopped)
	<-ctx.Done()

	return ctx.Err()
}

type lifetimeSubscriber struct {
	messaging.Subscriber
	stopped chan struct{}
}

func (subscriber lifetimeSubscriber) Subscribe(ctx context.Context, _ messaging.Handler) error {
	defer close(subscriber.stopped)
	<-ctx.Done()

	return ctx.Err()
}

// This regression starts real HTTP on loopback and exercises the supervisor
// used by Run. A disabled metrics server used to leave a result channel with
// no sender; the supervisor waited out the entire shutdown deadline after the
// application server and workers had already finished.
func TestRuntimeGracefulShutdownWithMetricsDisabledOrEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("metrics_enabled=%t", enabled), func(t *testing.T) {
			app := testShutdownApp(t)
			app.Config = noopTestConfig()
			app.Config.Infrastructure.Shutdown.Timeout = 10 * time.Second
			app.Config.Infrastructure.Shutdown.DrainDelay = 0
			app.Infrastructure.LifecycleState = adapterhealth.NewLifecycleState()
			taskStopped := make(chan struct{})
			app.Infrastructure.Task = lifetimeTask{app.Infrastructure.Task, taskStopped}
			consumerStopped := make(chan struct{})
			app.Infrastructure.Subscriber = lifetimeSubscriber{app.Infrastructure.Subscriber, consumerStopped}

			registry, err := messagingconsumers.NewRegistry(app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
			require.NoError(t, err)

			entered := make(chan struct{})
			unblock := make(chan struct{})
			var releaseOnce sync.Once
			releaseRequest := func() { releaseOnce.Do(func() { close(unblock) }) }
			t.Cleanup(releaseRequest)
			shutdownStarted := make(chan struct{})
			businessServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				close(entered)
				<-unblock
				w.WriteHeader(http.StatusNoContent)
			})}
			businessServer.RegisterOnShutdown(func() { close(shutdownStarted) })

			businessLn := bindShutdownTestListener(t)
			app.Config.Infrastructure.Metrics.Provider = adaptermetrics.PrometheusProvider
			app.Config.Infrastructure.Metrics.Prometheus.Enabled = enabled
			app.Config.Infrastructure.Metrics.Prometheus.Host = "127.0.0.1"
			app.Config.Infrastructure.Metrics.Prometheus.Port = 9090
			app.Config.Infrastructure.Metrics.Prometheus.Path = "/metrics"
			metrics, err := newMetricsHTTPServer(
				app.Config,
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
				app.Infrastructure.Logger,
				app.Infrastructure.ErrorReporter,
			)
			require.NoError(t, err)

			var metricsLn net.Listener
			if enabled {
				require.NotNil(t, metrics)
				metricsLn = bindShutdownTestListener(t)
			} else {
				require.Nil(t, metrics)
			}

			ctx, stop := context.WithCancel(context.Background())
			t.Cleanup(stop)
			stopped := make(chan error, 1)
			go func() {
				stopped <- app.serveUntilShutdown(ctx, runtimeServers{
					business: boundHTTPServer{server: &stdHTTPServer{srv: businessServer}, listen: businessLn},
					metrics:  boundHTTPServer{server: metrics, listen: metricsLn},
				}, registry)
			}()

			client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
			t.Cleanup(client.CloseIdleConnections)
			if enabled {
				err = requestShutdownTestURL(client, "http://"+metricsLn.Addr().String()+"/metrics")
				require.NoError(t, err)
			}

			served := make(chan error, 1)
			go func() { served <- requestShutdownTestURL(client, "http://"+businessLn.Addr().String()) }()
			waitShutdownTestSignal(t, entered, "request handler to start")
			stop()
			waitShutdownTestSignal(t, shutdownStarted, "HTTP shutdown to start")

			require.False(t, channelClosed(taskStopped), "in-flight request still needs task infrastructure")
			require.False(t, channelClosed(consumerStopped), "in-flight request still needs messaging")
			releaseRequest()

			select {
			case err = <-served:
				require.NoError(t, err, "in-flight HTTP request must complete")

			case <-time.After(4 * time.Second):
				t.Fatal("in-flight request did not complete")
			}

			select {
			case err = <-stopped:
				require.NoError(t, err)

			case <-time.After(4 * time.Second):
				t.Fatal("supervisor did not finish before its shutdown deadline")
			}

			require.True(t, channelClosed(taskStopped))
			require.True(t, channelClosed(consumerStopped))
			require.Error(t, requestShutdownTestURL(client, "http://"+businessLn.Addr().String()))
			if enabled {
				require.Error(t, requestShutdownTestURL(client, "http://"+metricsLn.Addr().String()+"/metrics"))
			}
		})
	}
}

func bindShutdownTestListener(t *testing.T) net.Listener {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	return ln
}

func requestShutdownTestURL(client *http.Client, url string) error {
	response, err := client.Get(url)
	if err != nil {
		return err
	}

	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("unexpected HTTP status %d", response.StatusCode)
	}

	return nil
}

func waitShutdownTestSignal(t *testing.T, signal <-chan struct{}, label string) {
	t.Helper()

	select {
	case <-signal:

	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func channelClosed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true

	default:
		return false
	}
}
