package otel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	adapterslog "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/slog"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

func testProvider(t *testing.T, sampler sdktrace.Sampler, trust bool) (*Provider, *tracetest.SpanRecorder) {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	p := newProvider(sdktrace.NewTracerProvider(sdktrace.WithSampler(sampler), sdktrace.WithSpanProcessor(recorder)), Config{ShutdownTimeout: time.Second, TrustRemoteParent: trust})
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	return p, recorder
}

func testEngine(p *Provider) *gin.Engine {
	r := gin.New()
	r.Use(gin.CustomRecovery(middleware.PanicRecovery(nil, nil)), p.HTTPMiddleware(), middleware.TraceID(p))
	return r
}

func TestHTTPTraceIdentityAndRemoteTrust(t *testing.T) {
	const remote = "4bf92f3577b34da6a3ce929d0e0e4736"
	for _, trust := range []bool{false, true} {
		t.Run(map[bool]string{true: "trusted", false: "public"}[trust], func(t *testing.T) {
			p, rec := testProvider(t, sdktrace.AlwaysSample(), trust)
			r := testEngine(p)
			r.GET("/users/:id", func(c *gin.Context) {
				sc := oteltrace.SpanContextFromContext(c.Request.Context())
				require.Equal(t, sc.TraceID().String(), coretrace.ID(c.Request.Context()))
				require.Equal(t, "req-existing", coretrace.RequestID(c.Request.Context()))
				require.Equal(t, "corr-existing", coretrace.CorrelationID(c.Request.Context()))
				c.JSON(200, gin.H{"trace_id": coretrace.ID(c.Request.Context())})
			})
			req := httptest.NewRequest("GET", "/users/private-id?token=private-token", nil)
			req.Header.Set("Traceparent", "00-"+remote+"-00f067aa0ba902b7-01")
			req.Header.Set("X-Trace-Id", "legacy-not-authoritative")
			req.Header.Set("X-Request-Id", "req-existing")
			req.Header.Set("X-Correlation-Id", "corr-existing")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, 200, w.Code)
			spans := rec.Ended()
			require.Len(t, spans, 1)
			id := spans[0].SpanContext().TraceID().String()
			require.Equal(t, id, w.Header().Get("X-Trace-Id"))
			require.Contains(t, w.Body.String(), id)
			require.Equal(t, "GET /users/:id", spans[0].Name())
			if trust {
				require.Equal(t, remote, id)
				require.True(t, spans[0].Parent().IsRemote())
			} else {
				require.NotEqual(t, remote, id)
				require.False(t, spans[0].Parent().IsValid())
			}
			for _, attr := range spans[0].Attributes() {
				require.NotContains(t, attr.Value.Emit(), "private-")
			}
		})
	}
}

func TestUnsampledStillHasOneTraceID(t *testing.T) {
	p, rec := testProvider(t, sdktrace.NeverSample(), false)
	r := testEngine(p)
	var id string
	r.GET("/unsampled", func(c *gin.Context) {
		id = oteltrace.SpanContextFromContext(c.Request.Context()).TraceID().String()
		require.Equal(t, id, coretrace.ID(c.Request.Context()))
		c.Status(204)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/unsampled", nil))
	require.Equal(t, id, w.Header().Get("X-Trace-Id"))
	require.Len(t, id, 32)
	require.Empty(t, rec.Ended())
}

func TestPanicAndServerError(t *testing.T) {
	p, rec := testProvider(t, sdktrace.AlwaysSample(), false)
	r := testEngine(p)
	r.GET("/panic", func(*gin.Context) { panic("private-panic-content") })
	r.GET("/failure", func(c *gin.Context) { c.Status(500) })
	for _, path := range []string{"/panic", "/failure"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 500, w.Code)
		require.Len(t, w.Header().Get("X-Trace-Id"), 32)
	}
	require.Len(t, rec.Ended(), 2)
	for _, span := range rec.Ended() {
		require.Equal(t, codes.Error, span.Status().Code)
		require.Empty(t, span.Status().Description)
		for _, attr := range span.Attributes() {
			require.NotContains(t, attr.Value.Emit(), "private-panic-content")
		}
	}
}

func TestHTTPToGRPCUsesSameTraceAndPropagatesParent(t *testing.T) {
	p, rec := testProvider(t, sdktrace.AlwaysSample(), false)
	listener := bufconn.Listen(1024 * 1024)
	defer listener.Close()
	parents := make(chan oteltrace.SpanContext, 2)
	correlations := make(chan []string, 2)
	server := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		headers := propagation.MapCarrier{}
		for _, key := range []string{"traceparent", "tracestate"} {
			if values := md.Get(key); len(values) > 0 {
				headers.Set(key, values[0])
			}
		}
		extracted := propagation.TraceContext{}.Extract(context.Background(), headers)
		parents <- oteltrace.SpanContextFromContext(extracted)
		correlations <- md.Get("x-correlation-id")
		return handler(ctx, req)
	}))
	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(server, healthServer)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	options := append(p.GRPCDialOptions(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	conn, err := grpc.NewClient("passthrough:///test", options...)
	require.NoError(t, err)
	defer conn.Close()
	client := healthpb.NewHealthClient(conn)
	// A non-HTTP job must not create another trace in phase 2.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.Check(ctx, &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	require.False(t, (<-parents).IsValid())
	<-correlations
	require.Empty(t, rec.Ended())
	r := testEngine(p)
	r.GET("/rpc", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		ctx = metadata.AppendToOutgoingContext(ctx, "x-correlation-id", coretrace.CorrelationID(ctx))
		_, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		require.NoError(t, err)
		c.Status(204)
	})
	req := httptest.NewRequest("GET", "/rpc", nil)
	req.Header.Set("X-Correlation-Id", "corr-1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 204, w.Code)
	remote := <-parents
	require.Equal(t, []string{"corr-1"}, <-correlations)
	spans := rec.Ended()
	require.Len(t, spans, 2)
	child, parent := spans[0], spans[1]
	require.Equal(t, oteltrace.SpanKindClient, child.SpanKind())
	require.Equal(t, oteltrace.SpanKindServer, parent.SpanKind())
	require.Equal(t, parent.SpanContext().TraceID(), child.SpanContext().TraceID())
	require.Equal(t, parent.SpanContext().SpanID(), child.Parent().SpanID())
	require.Equal(t, child.SpanContext().SpanID(), remote.SpanID())
	require.Equal(t, child.SpanContext().TraceID(), remote.TraceID())
	require.Equal(t, w.Header().Get("X-Trace-Id"), remote.TraceID().String())
}

func TestHTTPClientSpanAndNoSensitivePropagation(t *testing.T) {
	p, rec := testProvider(t, sdktrace.AlwaysSample(), false)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("traceparent") != "" {
			t.Error("trace context leaked to external destination")
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	client := &http.Client{Transport: p.WrapHTTPTransport(http.DefaultTransport), Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	r := testEngine(p)
	r.GET("/http", func(c *gin.Context) {
		req, err := http.NewRequestWithContext(c.Request.Context(), "GET", upstream.URL+"/secret?token=private", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		_, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		c.Status(204)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/http", nil))
	require.Equal(t, 204, w.Code)
	spans := rec.Ended()
	require.Len(t, spans, 2)
	require.Equal(t, spans[1].SpanContext().SpanID(), spans[0].Parent().SpanID())
	for _, attr := range spans[0].Attributes() {
		require.NotContains(t, attr.Value.Emit(), "private")
		require.NotContains(t, attr.Value.Emit(), "secret")
	}
}

func TestExcludedRoutesAndLegacyIDs(t *testing.T) {
	p, rec := testProvider(t, sdktrace.AlwaysSample(), false)
	r := testEngine(p)
	r.GET("/healthz/live", func(c *gin.Context) { c.Status(200) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/healthz/live", nil))
	require.Empty(t, rec.Ended())
	require.Len(t, w.Header().Get("X-Trace-Id"), 32)
	_, err := ulid.Parse(p.Generate())
	require.NoError(t, err)
	_, err = ulid.Parse(p.NewRequestID())
	require.NoError(t, err)
	_, err = uuid.Parse(p.NewCorrelationID())
	require.NoError(t, err)
	require.Len(t, p.NewTraceID(), 32)
	require.NotEqual(t, strings.Repeat("0", 32), p.NewTraceID())
}

// A saturated trace queue may lose observations, never business responses.
func TestBlockedExporterDoesNotBlockHTTP(t *testing.T) {
	exporter := &blockedExporter{entered: make(chan struct{}, 1), release: make(chan struct{})}
	sdk := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter,
		sdktrace.WithMaxQueueSize(1), sdktrace.WithMaxExportBatchSize(1),
		sdktrace.WithBatchTimeout(time.Millisecond), sdktrace.WithExportTimeout(10*time.Second)))
	p := newProvider(sdk, Config{ShutdownTimeout: 2 * time.Second})
	defer p.Close()
	defer close(exporter.release)
	r := testEngine(p)
	r.GET("/ok", func(c *gin.Context) { c.Status(204) })
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/ok", nil))
	select {
	case <-exporter.entered:
	case <-time.After(time.Second):
		t.Fatal("exporter did not start")
	}
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		for i := 0; i < 20; i++ {
			w = httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", "/ok", nil))
		}
		done <- w.Code
	}()
	select {
	case code := <-done:
		require.Equal(t, 204, code)
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP request blocked on tracing exporter")
	}
}

type blockedExporter struct {
	entered chan struct{}
	release chan struct{}
}

func (e *blockedExporter) ExportSpans(ctx context.Context, _ []sdktrace.ReadOnlySpan) error {
	select {
	case e.entered <- struct{}{}:
	default:
	}
	select {
	case <-e.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (*blockedExporter) Shutdown(context.Context) error { return nil }

func TestExporterRedactsRemoteErrorDescription(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	sdk := sdktrace.NewTracerProvider(sdktrace.WithSyncer(safeExporter{SpanExporter: exporter}))
	defer sdk.Shutdown(context.Background())
	_, span := sdk.Tracer("test").Start(context.Background(), "rpc")
	span.SetStatus(codes.Error, "private-customer-data")
	span.End()
	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, codes.Error, spans[0].Status.Code)
	require.Empty(t, spans[0].Status.Description)
}

func TestAccessLogMatchesExportedSpan(t *testing.T) {
	p, rec := testProvider(t, sdktrace.AlwaysSample(), false)
	var buf bytes.Buffer
	logger := adapterslog.New(&buf, nil, nil, corelog.JSONFormat, false)
	r := testEngine(p)
	r.Use(middleware.AccessLogger(logger, middleware.AccessLoggerOptions{}))
	r.GET("/correlation", func(c *gin.Context) { c.Status(204) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/correlation", nil))
	require.Equal(t, 204, w.Code)
	spans := rec.Ended()
	require.Len(t, spans, 1)
	var record map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record))
	require.Equal(t, w.Header().Get("X-Trace-Id"), record["trace_id"])
	require.Equal(t, spans[0].SpanContext().TraceID().String(), record["trace_id"])
	require.Equal(t, spans[0].SpanContext().SpanID().String(), record["span_id"])
}
