package pdf

import (
	"context"
	"errors"
)

// ErrEmptyHTML is returned when a render request carries no HTML.
var ErrEmptyHTML = errors.New("pdf: html is empty")

// ErrUnavailable is returned when no suitable PDF rendering provider is
// configured (for example the noop adapter in development). Callers must fail
// closed and must not invent or persist a document.
var ErrUnavailable = errors.New("pdf: no suitable PDF rendering provider is configured")

// Renderer renders self-contained HTML into a PDF document.
//
// The HTML must not reference external resources; implementations run
// sandboxed without network access and embed required fonts themselves.
type Renderer interface {
	// RenderHTML renders html into PDF bytes. Long content flows over multiple
	// pages. It must fail rather than return a partial document.
	RenderHTML(ctx context.Context, html string) ([]byte, error)
}

// PreviewRenderer renders a draft with an independent, visible preview notice.
// An ordinary Renderer must not be used as a fallback.
type PreviewRenderer interface {
	RenderPreviewHTML(ctx context.Context, html string) ([]byte, error)
}
