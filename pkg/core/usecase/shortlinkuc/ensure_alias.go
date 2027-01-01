package shortlinkuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// EnsureAliasInput carries static alias upsert inputs.
type EnsureAliasInput struct {
	// Code is the stable public alias (for example "pay").
	Code string

	// DestinationURL is the HTTPS destination browsers are redirected to.
	DestinationURL string
}

// EnsureAliasOutput reports the ensured alias short link.
type EnsureAliasOutput struct {
	// ShortLink is the persisted alias short link.
	ShortLink model.ShortLink
}

// EnsureAlias upserts a stable alias used by trusted internal flows.
func (uc *UseCase) EnsureAlias(
	ctx context.Context,
	input EnsureAliasInput,
) (EnsureAliasOutput, error) {
	const op = "shortlinkuc.UseCase.EnsureAlias"

	code := strings.TrimSpace(input.Code)
	if code == "" {
		return EnsureAliasOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: code is required", op),
		)
	}

	destination := strings.TrimSpace(input.DestinationURL)
	if err := uc.destinationPolicy.ValidateDestination(destination); err != nil {
		return EnsureAliasOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	now := uc.clock.Now().UTC()

	var ensured model.ShortLink

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			shortLinkQ := uc.shortLink.Tx(tx)

			id, idErr := parseShortLinkID(uc.idGenerator.Generate())
			if idErr != nil {
				return fmt.Errorf("%s: parse short link id: %w", op, idErr)
			}

			row, ensureErr := shortLinkQ.EnsureAlias(ctx, id, code, destination, now)
			if ensureErr != nil {
				return ensureErr
			}

			ensured = row
			return nil
		})
	})
	if err != nil {
		return EnsureAliasOutput{}, err
	}

	uc.businessMetrics.ShortLinkCreated(ctx, "alias")

	return EnsureAliasOutput{ShortLink: ensured}, nil
}
