package shortlinkuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/shortlinkdestination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// PublicPathPrefix is the public URL path prefix for short-link redirects.
	//
	// It is part of the public contract: SMS display URLs embed it and the HTTP
	// route registration mounts under it. Changing it breaks already-issued
	// short links, so both call sites must use this constant.
	PublicPathPrefix = "/s"

	defaultCodeLength    = 8
	maxCodeCreateRetries = 8
	codeAlphabet         = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

// UseCase orchestrates opaque short-link creation and resolution.
type UseCase struct {
	pool              repo.Pool
	shortLink         repo.ShortLink
	destinationPolicy shortlinkdestination.Policy
	clock             clock.Clock
	idGenerator       identifier.Generator
	businessMetrics   metrics.BusinessMetrics
	codeLength        int
}

// New constructs a short-link use case.
func New(
	pool repo.Pool,
	shortLink repo.ShortLink,
	destinationPolicy shortlinkdestination.Policy,
	clk clock.Clock,
	idGenerator identifier.Generator,
	businessMetrics metrics.BusinessMetrics,
) (*UseCase, error) {
	const op = "shortlinkuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if shortLink == nil {
		return nil, fmt.Errorf("%s: short link repository is required", op)
	}

	if destinationPolicy == nil {
		return nil, fmt.Errorf("%s: destination policy is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	return &UseCase{
		pool:              pool,
		shortLink:         shortLink,
		destinationPolicy: destinationPolicy,
		clock:             clk,
		idGenerator:       idGenerator,
		businessMetrics:   businessMetrics,
		codeLength:        defaultCodeLength,
	}, nil
}
