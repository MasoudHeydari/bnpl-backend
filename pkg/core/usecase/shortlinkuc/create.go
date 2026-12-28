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

// CreateOnTx stores a new short link inside an existing transaction so callers
// (for example repayment reminder dispatch) can compose Short Link, Reminder,
// and Outbox writes atomically.
func (uc *UseCase) CreateOnTx(
	ctx context.Context,
	tx repo.Tx,
	input CreateInput,
) (CreateOutput, error) {
	const op = "shortlinkuc.UseCase.CreateOnTx"

	if tx == nil {
		return CreateOutput{}, fmt.Errorf("%s: tx is required", op)
	}

	destination := strings.TrimSpace(input.DestinationURL)
	if err := uc.destinationPolicy.ValidateDestination(destination); err != nil {
		return CreateOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	now := uc.clock.Now().UTC()
	if input.ExpiresAt != nil && !input.ExpiresAt.After(now) {
		return CreateOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: expires_at must be in the future", op),
		)
	}

	shortLinkQ := uc.shortLink.Tx(tx)

	for attempt := 0; attempt < maxCodeCreateRetries; attempt++ {
		code, genErr := generateCode(uc.codeLength)
		if genErr != nil {
			return CreateOutput{}, fmt.Errorf("%s: generate code: %w", op, genErr)
		}

		id, idErr := parseShortLinkID(uc.idGenerator.Generate())
		if idErr != nil {
			return CreateOutput{}, fmt.Errorf("%s: parse short link id: %w", op, idErr)
		}

		row, createErr := shortLinkQ.Create(
			ctx,
			id,
			code,
			destination,
			input.ExpiresAt,
			now,
			now,
		)
		if createErr != nil {
			if cerr.IsCode(createErr, cerr.CodeConflict) {
				uc.businessMetrics.ShortLinkCodeCollision(ctx)
				continue
			}

			return CreateOutput{}, createErr
		}

		return CreateOutput{ShortLink: row}, nil
	}

	return CreateOutput{}, fmt.Errorf("%s: exhausted short link code retries", op)
}
