package commandreceipt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	defaultExecutionLease = 30 * time.Second
	defaultClaimAttempts  = 8
	defaultClaimBackoff   = 100 * time.Millisecond
	maxClaimBackoff       = 500 * time.Millisecond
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
	Clock     clock.Clock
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

	if req.Clock == nil {
		return zero, fmt.Errorf("%s: clock is required", op)
	}

	lease := req.Lease
	if lease <= 0 {
		lease = defaultExecutionLease
	}

	maxAttempts := int(lease/defaultClaimBackoff) + 2
	if maxAttempts < defaultClaimAttempts {
		maxAttempts = defaultClaimAttempts
	}

	createdAt := executionTime(req.Clock)
	if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, req.Operation, fingerprint); readErr != nil || found {
		return stored, readErr
	}

	var claimed repo.FinancialCommandExecution
	var owned bool
	for attempt := 0; attempt < maxAttempts; attempt++ {
		now := executionTime(req.Clock)
		leaseToken := uuid.New()
		var unresolvedErr error
		err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				ensured, ensureErr := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
					CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
					ImmutableInput: rawIntent, CreatedAt: createdAt,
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
							(ensured.LeaseUntil == nil || !ensured.LeaseUntil.After(now)))) {
					if markErr := store.MarkUnresolved(
						ctx,
						tx,
						req.CommandID,
						0,
						nil,
						now,
					); markErr != nil {
						if !cerr.IsCode(markErr, cerr.CodeConflict) {
							return markErr
						}

						stored, lockErr := store.Lock(ctx, tx, req.CommandID)
						if lockErr != nil {
							return lockErr
						}

						if stored.Status == repo.FinancialCommandSucceeded && len(stored.Result) > 0 {
							claimed = stored
							owned = false
							return nil
						}

						claimed = stored
						owned = false
						return nil
					}

					// Persist unresolved before returning the application error.
					// Returning the business error from this callback would roll
					// the transaction back and leave an expired dispatching row.
					unresolvedErr = cerr.ServiceUnavailable(fmt.Errorf("%s: settlement command remains unresolved", op))
					return nil
				}

				row, claimedNow, claimErr := store.Claim(ctx, tx, req.CommandID, leaseToken, now, lease)
				if claimErr != nil {
					return claimErr
				}

				claimed = row
				owned = claimedNow
				if !claimedNow {
					return nil
				}

				return store.MarkDispatching(ctx, tx, req.CommandID, row.Generation, leaseToken, now)
			})
		})
		if err != nil {
			return zero, err
		}

		if unresolvedErr != nil {
			if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, req.Operation, fingerprint); readErr != nil {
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

		if stored, found, readErr := readSucceeded[T](ctx, pool, store, req.CommandID, req.Operation, fingerprint); readErr != nil || found {
			return stored, readErr
		}

		timer := time.NewTimer(claimBackoff(attempt))
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}

			return zero, ctx.Err()

		case <-timer.C:
		}
	}

	if !owned {
		return zero, cerr.ServiceUnavailable(fmt.Errorf("%s: financial command is already executing", op))
	}

	result, sendErr := send(ctx)
	if sendErr != nil {
		finishedAt := executionTime(req.Clock)
		persistErr := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				if req.Policy == NeverReplayAmbiguous && ambiguousExternalError(sendErr) {
					return store.MarkUnresolved(
						ctx,
						tx,
						req.CommandID,
						claimed.Generation,
						claimed.LeaseToken,
						finishedAt,
					)
				}

				if claimed.LeaseToken == nil {
					return nil
				}

				return store.ReleaseLease(
					ctx,
					tx,
					req.CommandID,
					claimed.Generation,
					*claimed.LeaseToken,
					finishedAt,
				)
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

	finishedAt := executionTime(req.Clock)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return store.MarkSucceeded(ctx, tx, req.CommandID, encoded, finishedAt)
		})
	})
	if err != nil {
		stored, found, readErr := readSucceededResult[T](ctx, pool, store, req.CommandID, req.Operation, fingerprint)
		if readErr != nil {
			return zero, readErr
		}

		if found {
			if executionResultsEqual(stored.raw, encoded) {
				return stored.value, nil
			}

			return zero, cerr.Conflict(fmt.Errorf("%s: conflicting financial command result", op))
		}

		return zero, fmt.Errorf("%s: persist authoritative result: %w", op, err)
	}

	return result, nil
}

type storedSuccess[T any] struct {
	value T
	raw   json.RawMessage
}

func readSucceeded[T any](
	ctx context.Context,
	pool repo.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	operation string,
	fingerprint string,
) (T, bool, error) {
	stored, found, err := readSucceededResult[T](ctx, pool, store, id, operation, fingerprint)
	return stored.value, found, err
}

func readSucceededResult[T any](
	ctx context.Context,
	pool repo.Pool,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	operation string,
	fingerprint string,
) (storedSuccess[T], bool, error) {
	var zero storedSuccess[T]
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

	if stored.CommandID != id || stored.Operation != operation || stored.Fingerprint != fingerprint {
		return zero, false, cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
	}

	if stored.Status != repo.FinancialCommandSucceeded || len(stored.Result) == 0 {
		return zero, false, nil
	}

	decoded, err := decodeExecutionResult[T](stored.Result)
	if err != nil {
		return zero, false, err
	}

	return storedSuccess[T]{value: decoded, raw: stored.Result}, true, nil
}

func executionResultsEqual(stored, incoming json.RawMessage) bool {
	if !json.Valid(stored) || !json.Valid(incoming) {
		return false
	}

	if bytes.Equal(stored, incoming) {
		return true
	}

	var left any
	var right any
	leftDecoder := json.NewDecoder(bytes.NewReader(stored))
	leftDecoder.UseNumber()
	if err := leftDecoder.Decode(&left); err != nil {
		return false
	}

	rightDecoder := json.NewDecoder(bytes.NewReader(incoming))
	rightDecoder.UseNumber()
	if err := rightDecoder.Decode(&right); err != nil {
		return false
	}

	return reflect.DeepEqual(left, right)
}

func executionTime(clk clock.Clock) time.Time {
	return clk.Now().UTC()
}

func claimBackoff(attempt int) time.Duration {
	wait := defaultClaimBackoff
	for i := 0; i < attempt; i++ {
		wait *= 2
		if wait >= maxClaimBackoff {
			return maxClaimBackoff
		}
	}

	return wait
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
