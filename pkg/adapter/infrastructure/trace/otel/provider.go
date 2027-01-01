// Package otel implements process-owned OpenTelemetry tracing. No SDK types
// cross into core, and exporting is deliberately independent of business I/O.
package otel

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/credentials"

	adaptertrace "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/ulid"
	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

var _ coretrace.Provider = (*Provider)(nil)
var _ adaptertrace.Instrumentation = (*Provider)(nil)

// Config is validated before SDK construction. Endpoint uses an explicit
// http(s) URL; plaintext is only permitted when explicitly configured.
type Config struct {
	ServiceName       string
	Environment       string
	Endpoint          string
	Insecure          bool
	Sampler           string
	SamplerArg        float64
	ExportTimeout     time.Duration
	ShutdownTimeout   time.Duration
	TrustRemoteParent bool
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.ServiceName) == "" {
		return fmt.Errorf("otel service_name is required")
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Hostname() == "" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("otel endpoint must be an http(s) URL with host and port")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("otel endpoint port is invalid")
	}
	if (u.Scheme == "http") != c.Insecure {
		return fmt.Errorf("otel endpoint scheme and insecure setting disagree")
	}
	if c.ExportTimeout <= 0 || c.ShutdownTimeout <= 0 {
		return fmt.Errorf("otel timeouts must be positive")
	}
	_, err = c.sampler()
	return err
}

func (c Config) sampler() (sdktrace.Sampler, error) {
	switch c.Sampler {
	case "parentbased_always_on":
		return sdktrace.ParentBased(sdktrace.AlwaysSample()), nil
	case "parentbased_always_off":
		return sdktrace.ParentBased(sdktrace.NeverSample()), nil
	case "parentbased_traceidratio":
		if !(c.SamplerArg >= 0 && c.SamplerArg <= 1) {
			return nil, fmt.Errorf("otel sampler_arg must be between 0 and 1")
		}
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(c.SamplerArg)), nil
	default:
		return nil, fmt.Errorf("unsupported otel sampler %q", c.Sampler)
	}
}

// Provider owns one SDK tracer provider and keeps request/correlation/business
// ID generation compatible with the original ULID implementation.
type Provider struct {
	*ulid.Provider
	sdk               *sdktrace.TracerProvider
	tracer            oteltrace.Tracer
	propagator        propagation.TraceContext
	shutdownTimeout   time.Duration
	trustRemoteParent bool
	closeOnce         sync.Once
	closeErr          error
}

// New configures a non-blocking, bounded batch processor. The exporter dials
// lazily; collector unavailability is not a readiness dependency.
func New(ctx context.Context, c Config) (*Provider, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	options := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpointURL(c.Endpoint),
		otlptracegrpc.WithTimeout(c.ExportTimeout),
	}
	if c.Insecure {
		options = append(options, otlptracegrpc.WithInsecure())
	} else {
		options = append(options, otlptracegrpc.WithTLSCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})))
	}
	exporter, err := otlptracegrpc.New(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("initialize OTLP exporter: %w", err)
	}
	sampler, _ := c.sampler()
	sdk := sdktrace.NewTracerProvider(
		sdktrace.WithResource(newResource(c)),
		sdktrace.WithSampler(sampler),
		// Do not use WithBlocking: saturation must drop telemetry instead of
		// introducing I/O or backpressure in a business request/transaction.
		sdktrace.WithBatcher(
			safeExporter{SpanExporter: exporter},
			sdktrace.WithMaxQueueSize(2048),
			sdktrace.WithMaxExportBatchSize(512),
			sdktrace.WithBatchTimeout(time.Second),
			sdktrace.WithExportTimeout(c.ExportTimeout),
		),
	)
	return newProvider(sdk, c), nil
}

// newResource shares the application environment and uses build metadata when
// available; the service version is not a second manually maintained setting.
func newResource(c Config) *resource.Resource {
	attrs := []attribute.KeyValue{
		attribute.String("service.name", c.ServiceName),
		attribute.String("service.namespace", "dpay"),
		attribute.String("deployment.environment.name", c.Environment),
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		version := info.Main.Version
		if version == "" || version == "(devel)" {
			version = ""
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					version = setting.Value
					break
				}
			}
		}
		if version != "" {
			attrs = append(attrs, attribute.String("service.version", version))
		}
	}
	return resource.NewSchemaless(attrs...)
}

func newProvider(sdk *sdktrace.TracerProvider, c Config) *Provider {
	return &Provider{
		Provider:          ulid.New(),
		sdk:               sdk,
		tracer:            sdk.Tracer("github.com/parstis/bnpl-backend/trace"),
		shutdownTimeout:   c.ShutdownTimeout,
		trustRemoteParent: c.TrustRemoteParent,
	}
}

// NewTraceID supplies an opaque audit ID for non-instrumented entry points
// (background jobs are intentionally out of scope). It does not create a span.
// HTTP requests always use RequestTraceID and never mint a second ID.
func (p *Provider) NewTraceID() string {
	var id oteltrace.TraceID
	for !id.IsValid() {
		if _, err := rand.Read(id[:]); err != nil {
			panic(err)
		}
	}
	return id.String()
}

// RequestTraceID uses the real SDK span context, even when not sampled.
// Excluded endpoints still need a local audit identifier but export no span.
func (p *Provider) RequestTraceID(ctx context.Context, _ string) string {
	if sc := oteltrace.SpanContextFromContext(ctx); sc.IsValid() {
		return sc.TraceID().String()
	}
	return p.NewTraceID()
}

// Close flushes queued spans once within a bounded shutdown deadline.
func (p *Provider) Close() error {
	p.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), p.shutdownTimeout)
		defer cancel()
		p.closeErr = p.sdk.Shutdown(ctx)
	})
	return p.closeErr
}
