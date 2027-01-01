package merchantreferenceuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReconcileDue discovers existing outlets independently of Kafka. A durable
// bounded lease ensures a crash or failed reference read can be retried.
func (uc *UseCase) ReconcileDue(ctx context.Context) error {
	const op = "merchantreferenceuc.ReconcileDue"
	const batchSize = 8
	const interval = 5 * time.Minute
	const timeout = 30 * time.Second
	var failures error
	for range batchSize {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		now := uc.clock.Now()
		var merchantID model.ExternalMerchantID
		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var claimErr error
				versionsQ := uc.versions.Tx(tx)
				merchantID, claimErr = versionsQ.ClaimDueSync(ctx, now, now.Add(interval))
				return claimErr
			})
		})
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return failures
		}

		if err != nil {
			return errors.Join(failures, fmt.Errorf("%s: claim: %w", op, err))
		}

		syncCtx, cancel := context.WithTimeout(ctx, timeout)
		err = uc.reconcileMerchant(syncCtx, merchantID)
		cancel()
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: merchant %s: %w", op, merchantID, err))
		}
	}
	return failures
}

func (uc *UseCase) reconcileMerchant(ctx context.Context, merchantID model.ExternalMerchantID) error {
	const op = "merchantreferenceuc.reconcileMerchant"
	ref, err := uc.reference.GetMerchant(ctx, merchantID)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if ref.MerchantID != merchantID || ref.AggregateVersion <= 0 {
		return fmt.Errorf("%s: invalid merchant reference: %w", op, merchant.ErrProtocolFailure)
	}

	outlets, err := uc.listAllOutlets(ctx, merchantID)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	input := LifecycleInput{MerchantID: merchantID, InvalidateOutlets: true}
	if err := uc.recordReferenceKnowledge(ctx, ref, outlets); err != nil {
		return err
	}

	now := uc.clock.Now()
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return uc.applyProjections(ctx, tx, input, ref, outlets, now)
		})
	})
}
