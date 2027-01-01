package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/installmentpaymentreconciliation"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Reconciliation claims are scheduling fences, not authority to send a
// financial command. The ordinary immutable command and posting guards still
// apply. A crash leaves a bounded reservation rather than a poisoned queue.
const reconciliationClaimDuration = 2 * time.Minute
const maxReconciliationBackoff = 5 * time.Minute

func (uc *UseCase) ReconcileDue(ctx context.Context, limit int) error {
	const op = "repaymentbatchuc.UseCase.ReconcileDue"
	if limit < 1 {
		return cerr.InvalidArgument(fmt.Errorf("%s: limit must be positive", op))
	}

	now := uc.now()
	var due []repo.CollectionReconciliationClaim
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			var claimErr error
			due, claimErr = batchesQ.ClaimReconciliationDue(ctx, now, now.Add(reconciliationClaimDuration), limit)
			return claimErr
		})
	})
	if err != nil {
		return err
	}

	failures := uc.recoverCollectionSepCommands(ctx, limit)
	for _, claim := range due {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}

		if _, err := uc.reconcile(ctx, claim.BatchID, &claim); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: reconcile batch %s: %w", op, claim.BatchID, err))
			reason := reconciliationFailureReason(err)
			delay, delayErr := installmentpaymentreconciliation.RetryDelay(defaultReconciliationInterval, maxReconciliationBackoff, int(min(claim.ConsecutiveFailures, 15)+1))
			if delayErr != nil {
				return errors.Join(failures, delayErr)
			}

			if reason == "operational_review" || reason == "integrity_conflict" {
				delay = maxReconciliationBackoff
			}

			retryAt := uc.now().Add(delay)
			scheduleErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					batchesQ := uc.batches.Tx(tx)
					applied, err := batchesQ.ScheduleReconciliationClaim(ctx, claim, retryAt, reason)
					if err != nil {
						return err
					}

					if !applied {
						// A newer worker or authoritative transition superseded
						// this reservation. Its durable schedule wins.
						return nil
					}

					return nil
				})
			})
			if scheduleErr != nil {
				failures = errors.Join(failures, fmt.Errorf("%s: schedule batch %s: %w", op, claim.BatchID, scheduleErr))
			}
		}
	}

	return failures
}

func reconciliationFailureReason(err error) string {
	if errors.Is(err, errReconciliationEvidenceConflict) {
		return "integrity_conflict"
	}

	var classified *extcheckout.ClassifiedFailure
	if errors.As(err, &classified) && classified.Class.RequiresOperationalIntervention() {
		return "operational_review"
	}

	if cerr.IsCode(err, cerr.CodeConflict) {
		return "integrity_conflict"
	}

	return "reconciliation_failed"
}
