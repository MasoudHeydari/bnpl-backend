package otel

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.38.0"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// HTTPMiddleware instruments the synchronous server boundary. The existing
// PanicRecovery remains outermost: on panic this defer marks the span failed
// and lets that recovery middleware retain ownership of the HTTP response.
// Deliberately omit raw URLs, headers, payloads and panic contents.
func (p *Provider) HTTPMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.FullPath()
		if strings.HasSuffix(path, "/healthz/live") || strings.HasSuffix(path, "/healthz/ready") || strings.HasPrefix(path, "/swagger") {
			c.Next()
			return
		}
		ctx := c.Request.Context()
		options := []oteltrace.SpanStartOption{oteltrace.WithSpanKind(oteltrace.SpanKindServer)}
		// Public callers must not control local trace IDs or sampling. Enable remote
		// parent acceptance only behind a trusted gateway that sanitizes trace headers.
		if p.trustRemoteParent {
			ctx = p.propagator.Extract(ctx, propagation.HeaderCarrier(c.Request.Header))
		} else {
			options = append(options, oteltrace.WithNewRoot())
		}
		method := safeMethod(c.Request.Method)
		name := method
		if path != "" {
			name += " " + path
		}
		ctx, span := p.tracer.Start(ctx, name, options...)
		ctx = context.WithValue(ctx, synchronousRequest{}, true)
		c.Request = c.Request.WithContext(ctx)
		span.SetAttributes(attribute.String("http.request.method", method))
		if path != "" {
			span.SetAttributes(attribute.String("http.route", path))
		}
		completed := false
		defer func() {
			status := c.Writer.Status()
			if !completed {
				if !c.Writer.Written() {
					status = http.StatusInternalServerError
				}
				span.SetAttributes(semconv.ErrorTypeKey.String("panic"))
				span.SetStatus(codes.Error, "")
			}
			span.SetAttributes(attribute.Int("http.response.status_code", status))
			if status >= 500 {
				span.SetStatus(codes.Error, "")
			}
			span.End()
		}()
		c.Next()
		completed = true
	}
}

func safeMethod(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "CONNECT", "OPTIONS", "TRACE":
		return method
	default:
		return "_OTHER"
	}
}

// WrapHTTPTransport traces outbound HTTP only during an already-instrumented
// request. The client also calls third-party and merchant-controlled URLs: do
// not leak traceparent, query strings, URLs or secrets to those destinations.
func (p *Provider) WrapHTTPTransport(next http.RoundTripper) http.RoundTripper {
	return &transport{next: next, provider: p}
}

type transport struct {
	next     http.RoundTripper
	provider *Provider
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !hasSpan(req.Context()) {
		return t.next.RoundTrip(req)
	}
	method := safeMethod(req.Method)
	ctx, span := t.provider.tracer.Start(req.Context(), method, oteltrace.WithSpanKind(oteltrace.SpanKindClient))
	// On success the response body owns span completion, like the existing
	// HTTP bulkhead slot. On transport errors (or panic), finish here instead.
	transferred := false
	defer func() {
		if !transferred {
			span.End()
		}
	}()
	span.SetAttributes(attribute.String("http.request.method", method))
	resp, err := t.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		span.SetStatus(codes.Error, "")
		span.SetAttributes(semconv.ErrorTypeKey.String("transport_error"))
		return resp, err
	}
	if resp == nil {
		return resp, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= 400 {
		span.SetStatus(codes.Error, "")
	}
	if resp.Body != nil {
		resp.Body = &spanBody{ReadCloser: resp.Body, span: span}
		transferred = true
	}
	return resp, err
}

// spanBody never reads or retains response content; it only observes the
// existing EOF/Close lifecycle. Multiple closes cannot end a span twice.
type spanBody struct {
	io.ReadCloser
	span oteltrace.Span
	once sync.Once
}

func (b *spanBody) finish(err error) {
	b.once.Do(func() {
		if err != nil && err != io.EOF {
			b.span.SetStatus(codes.Error, "")
			b.span.SetAttributes(semconv.ErrorTypeKey.String("body_io_error"))
		}
		b.span.End()
	})
}
func (b *spanBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if err != nil {
		b.finish(err)
	}
	return n, err
}
func (b *spanBody) Close() error {
	err := b.ReadCloser.Close()
	b.finish(err)
	return err
}

// CloseIdleConnections preserves net/http's transport lifecycle contract.
func (t *transport) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// hasSpan is shared with the gRPC phase gate. Background/CLI work keeps its
// existing audit IDs until explicit asynchronous tracing is implemented.
type synchronousRequest struct{}

func hasSpan(ctx context.Context) bool {
	return ctx.Value(synchronousRequest{}) == true && oteltrace.SpanContextFromContext(ctx).IsValid()
}
