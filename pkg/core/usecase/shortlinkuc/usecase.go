package shortlinkuc

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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

func (uc *UseCase) observeResolveLatency(ctx context.Context, started time.Time) {
	uc.businessMetrics.ShortLinkResolveLatency(ctx, uc.clock.Now().UTC().Sub(started))
}

func parseShortLinkID(raw string) (model.ShortLinkID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return model.ShortLinkID{}, err
	}

	return model.ShortLinkID(id), nil
}

func generateCode(length int) (string, error) {
	const op = "shortlinkuc.generateCode"

	if length <= 0 {
		return "", fmt.Errorf("%s: length must be positive", op)
	}

	alphabetSize := big.NewInt(int64(len(codeAlphabet)))
	buf := make([]byte, length)

	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, alphabetSize)
		if err != nil {
			return "", fmt.Errorf("%s: read random: %w", op, err)
		}

		buf[i] = codeAlphabet[n.Int64()]
	}

	return string(buf), nil
}
