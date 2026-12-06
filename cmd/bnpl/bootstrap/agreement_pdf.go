package bootstrap

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

// newAgreementPDFRenderer builds the HTML-to-PDF renderer for agreement
// documents.
//
// Agreements are legal documents. The process talks to the dedicated Gotenberg
// service over HTTP; Chromium is never installed in the BNPL runtime image.
// Construction fails closed when configuration or dependencies are missing so
// a miswired deployment cannot generate agreements without a durable renderer.
//
// The adapter uses a dedicated net/http.Client (not the shared outbound HTTP
// client) so Gotenberg timeouts stay isolated from other integrations.
func newAgreementPDFRenderer(
	cfg config.Gotenberg,
	breaker circuitbreaker.CircuitBreaker,
	logger corelog.Logger,
) (corepdf.Renderer, error) {
	const op = "bootstrap.newAgreementPDFRenderer"

	renderer, err := gotenberg.New(gotenberg.Config{
		BaseURL:       cfg.BaseURL,
		Timeout:       cfg.Timeout,
		MaxConcurrent: cfg.MaxConcurrent,
		MaxBodyBytes:  cfg.MaxBodyBytes,
	}, breaker, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return renderer, nil
}
