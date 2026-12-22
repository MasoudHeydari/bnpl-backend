package commandreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	defaultExecutionLease = 30 * time.Second
	defaultClaimAttempts  = 8
	defaultClaimBackoff   = 50 * time.Millisecond
)

// ReplayPolicy decides whether an ambiguous external outcome may be resent.
type ReplayPolicy int

const (
	// ReplayExactIdempotent allows a later worker to resend the same identity
	// after a crash or timeout when the official contract guarantees exact replay.
	ReplayExactIdempotent ReplayPolicy = iota
	// NeverReplayAmbiguous retains a durable unresolved state and does not
	// resend a BusinessSettlement command after dispatch may have started.
	NeverReplayAmbiguous
)

// ExecutionRequest is the immutable local identity persisted before a network call.
type ExecutionRequest struct {
	CommandID uuid.UUID
	Operation string
	Intent    any
	Policy    ReplayPolicy
	Now       time.Time
	Lease     time.Duration
}

// RunExclusive persists command identity, claims a durable lease, and then
// invokes send outside any database transaction. A lease is not exactly-once
// execution; external idempotency remains required for crash recovery.
func RunExclusive[T any](
	ctx context.Context,
	pool repo.Pool,
	store repo.FinancialCommandExecutions,
	req ExecutionRequest,
	send func(context.Context) (T, error),
) (T, error) {
	const op = "commandreceipt.RunExclusive"

	var zero T
	if store == nil {
		return zero, cerr.ServiceUnavailable(fmt.Errorf("%s: financial command execution store is required", op))
	}

	if req.CommandID == uuid.Nil || req.Operation == "" {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: command identity is required", op))
	}

	fingerprint, err := Fingerprint(req.Intent)
	if err != nil {
		return zero, err
	}

	rawIntent, err := json.Marshal(req.Intent)
	if err != nil {
		return zero, fmt.Errorf("%s: encode immutable command input: %w", op, err)
	}

	if req.Now.IsZero() {
		return zero, fmt.Errorf("%s: execution time is required", op)
	}

	lease := req.Lease
	if lease <= 0 {
		lease = defaultExecutionLease
	}

	maxAttempts := int(lease/defaultClaimBackoff) + 2
	if maxAttempts < defaultClaimAttempts {
		maxAttempts = defaultClaimAttempts
	}

	if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, fingerprint); readErr != nil || found {
		return stored, readErr
	}

	var claimed repo.FinancialCommandExecution
	var owned bool
	for attempt := 0; attempt < maxAttempts; attempt++ {
		leaseToken := uuid.New()
		var unresolvedErr error
		err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				ensured, ensureErr := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
					CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
					ImmutableInput: rawIntent, CreatedAt: req.Now.UTC(),
				})
				if ensureErr != nil {
					return ensureErr
				}

				if ensured.Status == repo.FinancialCommandSucceeded && len(ensured.Result) > 0 {
					claimed = ensured
					owned = false
					return nil
				}

				if req.Policy == NeverReplayAmbiguous &&
					(ensured.Status == repo.FinancialCommandUnresolved ||
						(ensured.Status == repo.FinancialCommandDispatching &&
							(ensured.LeaseUntil == nil || !ensured.LeaseUntil.After(req.Now.UTC())))) {
					if markErr := store.MarkUnresolved(ctx, tx, req.CommandID, req.Now.UTC()); markErr != nil {
						return markErr
					}

					// Persist unresolved before returning the application error.
					// Returning the business error from this callback would roll
					// the transaction back and leave an expired dispatching row.
					unresolvedErr = cerr.ServiceUnavailable(fmt.Errorf("%s: settlement command remains unresolved", op))
					return nil
				}

				row, claimedNow, claimErr := store.Claim(ctx, tx, req.CommandID, leaseToken, req.Now.UTC(), lease)
				if claimErr != nil {
					return claimErr
				}

				claimed = row
				owned = claimedNow
				if !claimedNow {
					return nil
				}

				return store.MarkDispatching(ctx, tx, req.CommandID, row.Generation, leaseToken, req.Now.UTC())
			})
		})
		if err != nil {
			return zero, err
		}

		if unresolvedErr != nil {
			if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, fingerprint); readErr != nil {
				return zero, readErr
			} else if found {
				return stored, nil
			}

			return zero, unresolvedErr
		}

		if claimed.Status == repo.FinancialCommandSucceeded && len(claimed.Result) > 0 {
			return decodeExecutionResult[T](claimed.Result)
		}

		if owned {
			break
		}

		if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, fingerprint); readErr != nil || found {
			return stored, readErr
		}

		timer := time.NewTimer(defaultClaimBackoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()

		case <-timer.C:
		}
	}

	if !owned {
		return zero, cerr.ServiceUnavailable(fmt.Errorf("%s: financial command is already executing", op))
	}

	result, sendErr := send(ctx)
	if sendErr != nil {
		persistErr := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				if req.Policy == NeverReplayAmbiguous && ambiguousExternalError(sendErr) {
					return store.MarkUnresolved(ctx, tx, req.CommandID, req.Now.UTC())
				}

				if claimed.LeaseToken == nil {
					return nil
				}

				return store.ReleaseLease(ctx, tx, req.CommandID, claimed.Generation, *claimed.LeaseToken, req.Now.UTC())
			})
		})
		if persistErr != nil {
			return zero, errors.Join(sendErr, persistErr)
		}

		return zero, sendErr
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		return zero, fmt.Errorf("%s: encode authoritative result: %w", op, err)
	}

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, req.CommandID, encoded, req.Now.UTC())
		})
	})
	if err != nil {
		if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, fingerprint); readErr != nil {
			return zero, readErr
		} else if found {
			return stored, nil
		}

		return zero, fmt.Errorf("%s: persist authoritative result: %w", op, err)
	}

	return result, nil
}

func readSucceeded[T any](
	ctx context.Context,
	pool repo.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	fingerprint string,
) (T, bool, error) {
	var zero T
	var stored repo.FinancialCommandExecution
	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, lockErr := store.Lock(ctx, tx, id)
			if cerr.IsCode(lockErr, cerr.CodeResourceNotFound) {
				return nil
			}

			stored = row
			return lockErr
		})
	})
	if err != nil {
		return zero, false, err
	}

	if stored.CommandID == uuid.Nil {
		return zero, false, nil
	}

	if stored.Fingerprint != fingerprint {
		return zero, false, cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
	}

	if stored.Status != repo.FinancialCommandSucceeded || len(stored.Result) == 0 {
		return zero, false, nil
	}

	decoded, err := decodeExecutionResult[T](stored.Result)
	return decoded, err == nil, err
}

func decodeExecutionResult[T any](raw json.RawMessage) (T, error) {
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("commandreceipt.RunExclusive: decode stored result: %w", err)
	}

	return out, nil
}

func ambiguousExternalError(err error) bool {
	if err == nil {
		return false
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}

	return cerr.IsCode(err, cerr.CodeServiceUnavailable) ||
		cerr.IsCode(err, cerr.CodeExternalServiceUnavailable)
}
