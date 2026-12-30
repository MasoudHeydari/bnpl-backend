package trace

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIDRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := WithTraceID(context.Background(), "trace-1")
	require.Equal(t, "trace-1", ID(ctx))
	require.Empty(t, ID(context.Background()))
}

func TestRequestIDRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := WithRequestID(context.Background(), "req-1")
	require.Equal(t, "req-1", RequestID(ctx))
	require.Empty(t, RequestID(context.Background()))
}

func TestCorrelationIDRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := WithCorrelationID(context.Background(), "corr-1")
	require.Equal(t, "corr-1", CorrelationID(ctx))
	require.Empty(t, CorrelationID(context.Background()))
}

type stubProvider struct{}

func (stubProvider) Generate() string         { return "gen" }
func (stubProvider) NewTraceID() string       { return "trace-gen" }
func (stubProvider) NewRequestID() string     { return "req-gen" }
func (stubProvider) NewCorrelationID() string { return "corr-gen" }

func TestEnsureIdentifiers_FillsMissing(t *testing.T) {
	t.Parallel()

	ctx := EnsureIdentifiers(context.Background(), stubProvider{})
	require.Equal(t, "trace-gen", ID(ctx))
	require.Equal(t, "req-gen", RequestID(ctx))
	require.Equal(t, "corr-gen", CorrelationID(ctx))
}

func TestEnsureIdentifiers_PreservesExisting(t *testing.T) {
	t.Parallel()

	ctx := WithTraceID(context.Background(), "trace-keep")
	ctx = WithRequestID(ctx, "req-keep")
	ctx = WithCorrelationID(ctx, "corr-keep")

	ctx = EnsureIdentifiers(ctx, stubProvider{})
	require.Equal(t, "trace-keep", ID(ctx))
	require.Equal(t, "req-keep", RequestID(ctx))
	require.Equal(t, "corr-keep", CorrelationID(ctx))
}

func TestEnsureIdentifiers_ReplacesWhitespaceOnly(t *testing.T) {
	t.Parallel()

	ctx := WithCorrelationID(context.Background(), "   ")
	ctx = EnsureIdentifiers(ctx, stubProvider{})
	require.Equal(t, "corr-gen", CorrelationID(ctx))
}

func TestEnsureWorkerIdentifiersMarksOnlyGeneratedCorrelation(t *testing.T) {
	t.Parallel()

	ctx := EnsureWorkerIdentifiers(context.Background(), stubProvider{})
	require.Equal(t, "trace-gen", ID(ctx))
	require.Equal(t, "req-gen", RequestID(ctx))
	require.Equal(t, "corr-gen", CorrelationID(ctx))
	require.True(t, IsWorkerGeneratedCorrelationID(ctx))
	require.False(t, IsWorkerGeneratedCorrelationID(WithCorrelationID(ctx, CorrelationID(ctx))))

	durable := WithCorrelationID(ctx, "persisted-cancellation-correlation")
	require.Equal(t, "persisted-cancellation-correlation", CorrelationID(durable))
	require.False(t, IsWorkerGeneratedCorrelationID(durable))

	caller := WithCorrelationID(context.Background(), "caller-correlation")
	caller = EnsureWorkerIdentifiers(caller, stubProvider{})
	require.Equal(t, "caller-correlation", CorrelationID(caller))
	require.False(t, IsWorkerGeneratedCorrelationID(caller))
}

func TestEnsureWorkerIdentifiersDoesNotRegenerateExistingIDs(t *testing.T) {
	t.Parallel()

	provider := &countedProvider{}
	ctx := EnsureWorkerIdentifiers(context.Background(), provider)
	ctx = EnsureWorkerIdentifiers(ctx, provider)
	require.Equal(t, 1, provider.traces)
	require.Equal(t, 1, provider.requests)
	require.Equal(t, 1, provider.correlations)
	require.True(t, IsWorkerGeneratedCorrelationID(ctx))
}

type countedProvider struct {
	stubProvider
	traces, requests, correlations int
}

func (p *countedProvider) NewTraceID() string {
	p.traces++
	return p.stubProvider.NewTraceID()
}

func (p *countedProvider) NewRequestID() string {
	p.requests++
	return p.stubProvider.NewRequestID()
}

func (p *countedProvider) NewCorrelationID() string {
	p.correlations++
	return p.stubProvider.NewCorrelationID()
}
