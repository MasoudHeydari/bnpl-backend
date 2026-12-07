package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ExpireDue marks retiring payment-link versions whose grace window has elapsed
// as expired. Intended for a scheduled worker.
func (uc *UseCase) ExpireDue(ctx context.Context, input ExpireDueInput) (ExpireDueOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.ExpireDue"

	limit := input.Limit
	if limit <= 0 {
		limit = uc.cfg.ExpireBatchSize
	}

	var output ExpireDueOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					linkQ := uc.paymentLink.Tx(tx)
					now := uc.clock.Now().UTC()

					due, err := linkQ.ClaimDueRetiring(ctx, now, limit)
					if err != nil {
						return fmt.Errorf("%s: claim due retiring: %w", op, err)
					}

					for _, link := range due {
						_, err := linkQ.MarkExpired(ctx, link.ID, now)
						if err != nil {
							return fmt.Errorf("%s: expire link: %w", op, err)
						}

						output.ExpiredCount++
					}

					return nil
				},
			)
		},
	)
	if err != nil {
		return ExpireDueOutput{}, err
	}

	return output, nil
}
