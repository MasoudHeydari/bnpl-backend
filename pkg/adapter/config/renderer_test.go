package config

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	adapterpdf "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

func TestRenderer_NewPDFRenderer_NoopDevelopment(t *testing.T) {
	t.Parallel()

	r := Renderer{Provider: adapterpdf.NoopProvider}
	validationErr := r.validate(model.DevelopmentRuntimeEnvironment)
	if buildprofile.IsProduction() {
		require.ErrorContains(t, validationErr, "not allowed in production")

		return
	}

	require.NoError(t, validationErr)

	renderer, err := r.newPDFRendererInfrastructure(cbnoop.New(), lognoop.New())
	require.NoError(t, err)

	pdf, err := renderer.RenderHTML(context.Background(), "<html><body>x</body></html>")
	require.ErrorIs(t, err, corepdf.ErrUnavailable)
	require.Nil(t, pdf)
}

func TestRenderer_NewPDFRenderer_NoopAllowsEmptyGotenberg(t *testing.T) {
	t.Parallel()

	r := Renderer{Provider: adapterpdf.NoopProvider}
	validationErr := r.validate(model.DevelopmentRuntimeEnvironment)
	if buildprofile.IsProduction() {
		require.ErrorContains(t, validationErr, "not allowed in production")

		return
	}

	require.NoError(t, validationErr)

	_, err := r.newPDFRendererInfrastructure(nil, nil)
	require.NoError(t, err)
}

func TestRenderer_NewPDFRenderer_GotenbergRequiresConfig(t *testing.T) {
	t.Parallel()

	r := Renderer{Provider: adapterpdf.GotenbergProvider}
	require.Error(t, r.validate(model.DevelopmentRuntimeEnvironment))

	r.Gotenberg.BaseURL = "http://gotenberg:3000"
	require.NoError(t, r.validate(model.DevelopmentRuntimeEnvironment))

	renderer, err := r.newPDFRendererInfrastructure(cbnoop.New(), lognoop.New())
	require.NoError(t, err)
	require.NotNil(t, renderer)
}

func TestRenderer_NewPDFRenderer_UnknownProvider(t *testing.T) {
	t.Parallel()

	r := Renderer{Provider: "unknown"}
	require.Error(t, r.validate(model.DevelopmentRuntimeEnvironment))

	_, err := r.newPDFRendererInfrastructure(cbnoop.New(), lognoop.New())
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported pdf renderer provider")
}

func TestRenderer_NewPDFRenderer_EmptyProvider(t *testing.T) {
	t.Parallel()

	r := Renderer{}
	err := r.validate(model.DevelopmentRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "provider is required")
}

func TestRenderer_ProductionRejectsNoop(t *testing.T) {
	t.Parallel()

	r := Renderer{Provider: adapterpdf.NoopProvider}
	err := r.validate(model.ProductionRuntimeEnvironment)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not allowed in production")
}

func TestRenderer_NoopDoesNotInventPDF(t *testing.T) {
	t.Parallel()

	renderer, err := (Renderer{Provider: adapterpdf.NoopProvider}).
		newPDFRendererInfrastructure(cbnoop.New(), lognoop.New())
	require.NoError(t, err)

	pdf, err := renderer.RenderHTML(context.Background(), "<html></html>")
	require.True(t, errors.Is(err, corepdf.ErrUnavailable))
	require.Empty(t, pdf)
}
