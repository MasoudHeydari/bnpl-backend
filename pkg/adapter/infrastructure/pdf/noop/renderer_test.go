package noop_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	pdfnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/noop"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

func TestRenderer_RenderHTML_ReturnsUnavailable(t *testing.T) {
	t.Parallel()

	pdf, err := pdfnoop.New().RenderHTML(context.Background(), "<html><body>x</body></html>")
	require.ErrorIs(t, err, corepdf.ErrUnavailable)
	require.Nil(t, pdf)
	require.False(t, errors.Is(err, corepdf.ErrEmptyHTML))
}

func TestRenderer_RenderHTML_EmptyHTML(t *testing.T) {
	t.Parallel()

	pdf, err := pdfnoop.New().RenderHTML(context.Background(), "")
	require.ErrorIs(t, err, corepdf.ErrEmptyHTML)
	require.Nil(t, pdf)
}
