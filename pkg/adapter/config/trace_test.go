package config

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adaptertrace "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	traceotel "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/otel"
	traceulid "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/ulid"
	"github.com/parstis/bnpl-backend/pkg/core/event/audit"
	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

func TestTraceProviderSelection(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []adaptertrace.Provider{"", adaptertrace.ULIDProvider, adaptertrace.NoopProvider} {
		p, err := (Trace{Provider: mode}).newTraceInfrastructure(ctx, "development")
		require.NoError(t, err)
		if mode == adaptertrace.NoopProvider {
			require.IsType(t, &tracenoop.Provider{}, p)
			require.NotEqual(t, "incoming", adaptertrace.RequestTraceID(p, ctx, "incoming"))
		} else {
			require.IsType(t, &traceulid.Provider{}, p)
			require.Equal(t, "incoming", adaptertrace.RequestTraceID(p, ctx, "incoming"))
		}
		_, ok := p.(adaptertrace.Instrumentation)
		require.False(t, ok)
		_, _, err = audit.EnvelopeIDsFromContext(coretrace.EnsureIdentifiers(ctx, p))
		require.NoError(t, err)
	}
	_, err := (Trace{Provider: "invalid"}).newTraceInfrastructure(ctx, "development")
	require.Error(t, err)
}

func TestTraceOTELValidationAndStartupWithoutCollector(t *testing.T) {
	c := Trace{Provider: adaptertrace.OTELProvider, OTEL: TraceOTEL{ServiceName: "bnpl-service", Endpoint: "http://127.0.0.1:1", Insecure: true, Sampler: "parentbased_always_on", ExportTimeoutMilliseconds: 100, ShutdownTimeout: time.Second}}
	require.NoError(t, c.validate("development"))
	p, err := c.newTraceInfrastructure(context.Background(), "development")
	require.NoError(t, err)
	require.IsType(t, &traceotel.Provider{}, p)
	require.NoError(t, p.(adaptertrace.Instrumentation).Close())
	c.OTEL.Insecure = false
	require.Error(t, c.validate("development"))
	c.OTEL.Insecure = true
	c.OTEL.Sampler = "parentbased_traceidratio"
	c.OTEL.SamplerArg = 2
	require.Error(t, c.validate("development"))
	c.OTEL.SamplerArg = .1
	require.NoError(t, c.validate("development"))
	c.OTEL.Endpoint = "http://localhost:99999"
	require.Error(t, c.validate("development"))
}
