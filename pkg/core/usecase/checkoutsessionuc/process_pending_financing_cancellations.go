package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

// The local claim is only a scheduling reservation. The contract locks and
// durable cancellation Saga remain the sole financial authority.
const pendingCancellationClaimDuration = 2 * time.Minute

// ProcessPendingFinancingCancellations resumes timeout compensation from
// persistent checkout state. It never considers timeout itself a cancellation
// receipt. The customer/contract locks and Saga serialize the financial action.
func (uc *UseCase) ProcessPendingFinancingCancellations(ctx context.Context) error {
	const op = "checkoutsessionuc.UseCase.ProcessPendingFinancingCancellations"

	now := uc.clock.Now().UTC()
	var claims []repo.PendingFinancingCancellationClaim
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			sessionQ := uc.checkoutSession.Tx(tx)
			var err error
			claims, err = sessionQ.ClaimPendingFinancingCancellations(ctx, now, now.Add(pendingCancellationClaimDuration), uc.expiryBatchSize)
			return err
		})
	})
	if err != nil {
		return fmt.Errorf("%s: claim local cancellation work: %w", op, err)
	}

	var failures []error
	for _, claim := range claims {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}

		started, startErr := uc.contractUC.StartVerificationTimeoutCancellation(ctx, claim.SessionID)
		if startErr != nil {
			failures = append(failures, fmt.Errorf("%s: start cancellation %s: %w", op, claim.SessionID, startErr))
		}

		// A completed Saga may be observed later, even after a restart. The
		// financial result and exposure release were atomic at the contract;
		// this updates only the corresponding checkout and durable outbox.
		finalized := false
		finalizeErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				now := uc.clock.Now().UTC()
				sessionQ := uc.checkoutSession.Tx(tx)
				updated, err := sessionQ.FinalizeVerificationCancellation(ctx, claim.SessionID, now)
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return nil
				}

				if err != nil {
					return err
				}

				if err := uc.lifecycle.Enqueue(ctx, tx, updated, checkoutlifecycle.EventTypeCanceled, now); err != nil {
					return err
				}

				finalized = true
				return nil
			})
		})
		if finalizeErr != nil {
			failures = append(failures, fmt.Errorf("%s: finalize cancellation %s: %w", op, claim.SessionID, finalizeErr))
		}

		if finalized && finalizeErr == nil {
			continue
		}

		reason, delay := pendingCancellationRetry(claim.Generation, started, startErr, finalizeErr)
		retryAt := uc.clock.Now().UTC().Add(delay)
		// The pre-processing claim was committed separately. Even if the
		// following transaction fails or its ACK is lost, it is not possible
		// for the damaged row to monopolize the queue's head every tick.
		scheduleErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				sessionQ := uc.checkoutSession.Tx(tx)
				return sessionQ.SchedulePendingFinancingCancellation(ctx, claim, retryAt, reason)
			})
		})
		if scheduleErr != nil {
			failures = append(failures, fmt.Errorf("%s: schedule cancellation %s: %w", op, claim.SessionID, scheduleErr))
		}
	}

	return errors.Join(failures...)
}

// The schedule is for local queue work, not a cap on reconciliation reads or
// durable FC command dispatches. Persist only a safe operational category.
// Integrity incidents are revisited slowly so authoritative repairs can be
// detected; they never authorize a new financial command.
func pendingCancellationRetry(generation int64, started bool, startErr, finalizeErr error) (string, time.Duration) {
	if errors.Is(startErr, contractuc.ErrCancellationPreflightIntegrity) ||
		errors.Is(startErr, commandreceipt.ErrFinancialEvidenceConflict) ||
		cerr.IsCode(startErr, cerr.CodeIdempotencyConflict) {
		return "integrity_review", time.Hour
	}

	if finalizeErr != nil {
		return "infrastructure", cancellationRetryBackoff(generation)
	}

	if errors.Is(startErr, commandreceipt.ErrFinancialResultPending) || started {
		return "pending_outcome", cancellationRetryBackoff(generation)
	}

	// Repository mappings can wrap serialization/lock conflicts in a public
	// Conflict error. SQLSTATE is a driver-independent error capability;
	// classifying it does not import the PostgreSQL adapter into Core.
	var sqlState interface{ SQLState() string }
	if errors.As(startErr, &sqlState) {
		return "infrastructure", cancellationRetryBackoff(generation)
	}

	if cerr.IsCode(startErr, cerr.CodeConflict) {
		return "local_conflict", cancellationRetryBackoff(generation)
	}

	if startErr != nil {
		return "infrastructure", cancellationRetryBackoff(generation)
	}

	return "ineligible", cancellationRetryBackoff(generation)
}

func cancellationRetryBackoff(generation int64) time.Duration {
	const base = 30 * time.Second
	const capDelay = 5 * time.Minute
	// Avoid overflow even when a row remains unresolved for years.
	for delay, attempt := base, int64(1); ; attempt++ {
		if delay >= capDelay {
			return capDelay
		}

		if attempt >= generation {
			return delay
		}

		delay *= 2
	}
}
