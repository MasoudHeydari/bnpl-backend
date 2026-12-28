package shortlinkuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateInput carries short-link creation inputs.
type CreateInput struct {
	// DestinationURL is the HTTPS destination browsers are redirected to.
	DestinationURL string

	// ExpiresAt is an optional absolute expiry instant.
	ExpiresAt *time.Time
}

// CreateOutput reports a newly created short link.
type CreateOutput struct {
	// ShortLink is the persisted short link.
	ShortLink model.ShortLink
}

// Create stores a new short link with a cryptographically unpredictable code.
func (uc *UseCase) Create(ctx context.Context, input CreateInput) (CreateOutput, error) {
	var created CreateOutput

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			out, createErr := uc.CreateOnTx(ctx, tx, input)
			if createErr != nil {
				return createErr
			}

			created = out
			return nil
		})
	})
	if err != nil {
		return CreateOutput{}, err
	}

	uc.businessMetrics.ShortLinkCreated(ctx, "generated")

	return created, nil
}
