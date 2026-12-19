package bootstrap

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

// newAgreementPDFRenderer builds the HTML-to-PDF renderer for agreement
// documents from infrastructure.renderer.provider.
//
// Agreements are legal documents. The selected provider is constructed here;
// use cases never branch on noop vs gotenberg. Chromium is never installed in
// the BNPL runtime image. Construction fails closed when configuration or
// dependencies are missing so a miswired deployment cannot generate agreements
// without a durable renderer (or an explicit development noop that refuses
// RenderHTML).
func newAgreementPDFRenderer(
	cfg *config.Config,
	breaker circuitbreaker.CircuitBreaker,
	logger corelog.Logger,
) (corepdf.Renderer, error) {
	const op = "bootstrap.newAgreementPDFRenderer"

	if cfg == nil {
		return nil, fmt.Errorf("%s: config is required", op)
	}

	renderer, err := cfg.NewPDFRendererInfrastructure(breaker, logger)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return renderer, nil
}
