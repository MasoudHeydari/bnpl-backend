package noop

import (
	"context"

	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

var _ corepdf.Renderer = (*Renderer)(nil)

// Renderer is a PDF renderer that never produces bytes.
type Renderer struct{}

// New constructs a noop PDF renderer.
func New() *Renderer {
	return &Renderer{}
}

// RenderHTML always fails with corepdf.ErrUnavailable. It never returns an
// empty successful PDF.
func (Renderer) RenderHTML(_ context.Context, html string) ([]byte, error) {
	if html == "" {
		return nil, corepdf.ErrEmptyHTML
	}

	return nil, corepdf.ErrUnavailable
}
