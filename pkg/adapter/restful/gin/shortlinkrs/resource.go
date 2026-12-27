package shortlinkrs

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"
)

type resource struct {
	shortLink *shortlinkuc.UseCase
}

// RegisterOptions configures short-link HTTP route registration.
type RegisterOptions struct {
	// PublicHost scopes redirect routes to requests whose Host header matches
	// (without port). Required for mounting: without it no public redirect
	// route is registered.
	PublicHost string

	// DynamicCodes registers `GET /s/:code` for generated short-link codes.
	// Only effective when PublicHost is set.
	DynamicCodes bool
}

// Register attaches unauthenticated short-link redirect routes under /s on the
// root HTTP surface when a validated public host is configured.
//
// gin.IRouter is intentional: these redirects mount outside /api/v1.
func Register(
	router gin.IRouter,
	shortLink *shortlinkuc.UseCase,
	opts RegisterOptions,
) {
	if shortLink == nil {
		return
	}

	host := strings.TrimSpace(opts.PublicHost)
	if host == "" || !opts.DynamicCodes {
		return
	}

	r := router.Group(shortlinkuc.PublicPathPrefix, requireHost(host))
	r.GET("/:code", ResolveHandler(shortLink))
}
