// Package noop disables distributed tracing while preserving audit identifiers.
package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/ulid"
	coretrace "github.com/parstis/bnpl-backend/pkg/core/trace"
)

var _ coretrace.Provider = (*Provider)(nil)

// Provider retains the existing opaque ID generator. Audit events require a
// non-empty trace ID even when tracing is disabled; it is local-only in noop.
type Provider struct{ *ulid.Provider }

func New() *Provider { return &Provider{Provider: ulid.New()} }

// RequestTraceID intentionally ignores incoming tracing headers in noop mode.
func (p *Provider) RequestTraceID(_ context.Context, _ string) string { return p.NewTraceID() }
