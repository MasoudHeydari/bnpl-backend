package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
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

					expiredPoints, pointErr := uc.expireDuePublishedPointLinks(ctx, tx, now, limit)
					if pointErr != nil {
						return pointErr
					}

					output.ExpiredCount += expiredPoints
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

func (uc *UseCase) expireDuePublishedPointLinks(
	ctx context.Context,
	tx repo.Tx,
	now time.Time,
	limit int,
) (int, error) {
	linksQ := uc.paymentLink.Tx(tx)
	pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
	if !ok {
		return 0, nil
	}

	due, err := linksQ.ClaimDuePointRetiring(ctx, now, limit)
	if err != nil {
		return 0, err
	}

	expired := 0
	for _, row := range due {
		if row.MerchantAcceptancePointID == nil {
			continue
		}

		scope := model.MerchantPointPaymentLinkScope{
			MerchantProfileID:  row.MerchantProfileID,
			ExternalMerchantID: row.ExternalMerchantID,
			AcceptancePointID:  *row.MerchantAcceptancePointID,
		}
		if err := pointLinksQ.TransitionPointVersion(
			ctx,
			scope,
			row.ID,
			model.RetiringMerchantPaymentLinkStatus,
			model.ExpiredMerchantPaymentLinkStatus,
			nil,
			now,
		); err != nil {
			return expired, err
		}

		expired++
	}

	return expired, nil
}

// ExpireDueInput bounds a background expiry sweep.
type ExpireDueInput struct {
	Limit int
}

// ExpireDueOutput reports how many retiring links were expired.
type ExpireDueOutput struct {
	ExpiredCount int
}
