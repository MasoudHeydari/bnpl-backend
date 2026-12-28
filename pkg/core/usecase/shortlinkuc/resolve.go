package shortlinkuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ResolveOutput carries a successful short-link resolution.
type ResolveOutput struct {
	// DestinationURL is the HTTPS location to redirect to.
	DestinationURL string

	// ShortLink is the resolved short link row.
	ShortLink model.ShortLink
}

// Resolve looks up a public code and returns its active destination.
func (uc *UseCase) Resolve(ctx context.Context, code string) (ResolveOutput, error) {
	const op = "shortlinkuc.UseCase.Resolve"

	started := uc.clock.Now().UTC()
	code = strings.TrimSpace(code)
	if code == "" {
		uc.businessMetrics.ShortLinkResolved(ctx, "invalid")
		return ResolveOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: code is required", op))
	}

	var link model.ShortLink

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		shortLinkQ := uc.shortLink.Conn(conn)
		row, getErr := shortLinkQ.GetByCode(ctx, code)
		if getErr != nil {
			return getErr
		}

		link = row
		return nil
	})
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			uc.businessMetrics.ShortLinkResolved(ctx, "unknown")
			uc.observeResolveLatency(ctx, started)
			return ResolveOutput{}, err
		}

		uc.businessMetrics.ShortLinkResolved(ctx, "error")
		uc.observeResolveLatency(ctx, started)
		return ResolveOutput{}, err
	}

	now := uc.clock.Now().UTC()
	if link.IsRevoked() {
		uc.businessMetrics.ShortLinkResolved(ctx, "revoked")
		uc.observeResolveLatency(ctx, started)
		return ResolveOutput{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: short link revoked", op),
		)
	}

	if link.IsExpired(now) {
		uc.businessMetrics.ShortLinkResolved(ctx, "expired")
		uc.observeResolveLatency(ctx, started)
		return ResolveOutput{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: short link expired", op),
		)
	}

	uc.businessMetrics.ShortLinkResolved(ctx, "ok")
	uc.observeResolveLatency(ctx, started)

	return ResolveOutput{
		DestinationURL: link.DestinationURL,
		ShortLink:      link,
	}, nil
}

func (uc *UseCase) observeResolveLatency(ctx context.Context, started time.Time) {
	uc.businessMetrics.ShortLinkResolveLatency(ctx, uc.clock.Now().UTC().Sub(started))
}
