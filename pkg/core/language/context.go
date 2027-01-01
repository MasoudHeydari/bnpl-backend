// Package language carries the caller's display language preference across
// transport boundaries, independently of business identity and authorization.
package language

import (
	"context"
	"strings"
)

type acceptLanguageKey struct{}

// WithAcceptLanguage records the request's original language preference.
// A missing preference remains empty so the provider can apply its default.
func WithAcceptLanguage(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, acceptLanguageKey{}, strings.TrimSpace(value))
}

// AcceptLanguage returns the explicit request preference, if any.
func AcceptLanguage(ctx context.Context) string {
	value, _ := ctx.Value(acceptLanguageKey{}).(string)

	return value
}
