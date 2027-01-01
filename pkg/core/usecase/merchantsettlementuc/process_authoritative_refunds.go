package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessAuthoritativeRefunds applies due per-contract revisions in producer
// sequence. Business and transport conflicts retain the durable event for retry.
func (uc *UseCase) ProcessAuthoritativeRefunds(ctx context.Context) error {
	const op = "merchantsettlementuc.UseCase.ProcessAuthoritativeRefunds"
	var work []model.AuthoritativeMerchantRefund
	now := uc.clock.Now().UTC()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			queueQ := uc.adjustment.Tx(tx)
			var err error
			work, err = queueQ.DueRefunds(ctx, now, uc.settings.BatchSize)

			return err
		})
	})
	if err != nil {
		return fmt.Errorf("%s: read refund inbox: %w", op, err)
	}

	var jobsErr error
	for _, job := range work {
		err := uc.applyRefundEvent(ctx, job)
		if err == nil {
			continue
		}

		if !errors.Is(err, ErrSettlementInFlight) && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: apply queued refund: %w", op, err))
		}

		retryErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				queueQ := uc.adjustment.Tx(tx)
				return queueQ.MarkRefund(ctx, repo.MarkMerchantRefund{
					EventID: job.EventID, NextAttemptAt: now.Add(max(uc.settings.ReconcileDelay, time.Minute)),
				})
			})
		})
		if retryErr != nil {
			jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: defer refund: %w", op, retryErr))
		}
	}

	return jobsErr
}
