package config

import (
	"context"
	"fmt"
	"time"

	adaptertrace "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	traceotel "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/otel"
	traceulid "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/ulid"
	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

// Trace selects the adapter for request tracing; all providers preserve the
// existing request, correlation and generic identifier generation contracts.
// An omitted provider retains the historical ULID behavior.
type Trace struct {
	Provider adaptertrace.Provider `yaml:"provider"`
	Noop     Noop                  `yaml:"noop"`
	ULID     TraceULID             `yaml:"ulid"`
	OTEL     TraceOTEL             `yaml:"otel"`
}

// TraceULID has no provider-specific options.
type TraceULID struct{}

// TraceOTEL configures only traces, not OTel metrics or log export.
type TraceOTEL struct {
	ServiceName string  `yaml:"service_name"`
	Endpoint    string  `yaml:"endpoint"`
	Insecure    bool    `yaml:"insecure"`
	Sampler     string  `yaml:"sampler"`
	SamplerArg  float64 `yaml:"sampler_arg"`
	// ExportTimeoutMilliseconds follows OTEL_EXPORTER_OTLP_TIMEOUT units.
	ExportTimeoutMilliseconds int           `yaml:"export_timeout_ms"`
	ShutdownTimeout           time.Duration `yaml:"shutdown_timeout"`
	// TrustRemoteParent permits upstream W3C context only at a trusted boundary.
	TrustRemoteParent bool `yaml:"trust_remote_parent"`
}

func (t TraceOTEL) adapterConfig(environment string) traceotel.Config {
	return traceotel.Config{
		ServiceName:       t.ServiceName,
		Environment:       environment,
		Endpoint:          t.Endpoint,
		Insecure:          t.Insecure,
		Sampler:           t.Sampler,
		SamplerArg:        t.SamplerArg,
		ExportTimeout:     time.Duration(t.ExportTimeoutMilliseconds) * time.Millisecond,
		ShutdownTimeout:   t.ShutdownTimeout,
		TrustRemoteParent: t.TrustRemoteParent,
	}
}

func (t Trace) validate(environment string) error {
	switch t.Provider {
	case "", adaptertrace.NoopProvider, adaptertrace.ULIDProvider:
		return nil
	case adaptertrace.OTELProvider:
		return t.OTEL.adapterConfig(environment).Validate()
	default:
		return fmt.Errorf("unsupported trace provider %q", t.Provider)
	}
}

func (t Trace) newTraceInfrastructure(ctx context.Context, environment string) (coretrace.Provider, error) {
	switch t.Provider {
	case "", adaptertrace.ULIDProvider:
		return traceulid.New(), nil
	case adaptertrace.NoopProvider:
		return tracenoop.New(), nil
	case adaptertrace.OTELProvider:
		return traceotel.New(ctx, t.OTEL.adapterConfig(environment))
	default:
		return nil, fmt.Errorf("config.Trace.newTraceInfrastructure: unsupported trace provider %q", t.Provider)
	}
}
