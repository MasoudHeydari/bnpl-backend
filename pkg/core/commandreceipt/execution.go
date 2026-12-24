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

const defaultExecutionLease = 30 * time.Second

// ErrExecutionInProgress means another worker owns the active command lease.
// It is retryable and does not establish a financial outcome.
var ErrExecutionInProgress = errors.New("financial command is already executing")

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

	if err := ctx.Err(); err != nil {
		return zero, err
	}

	var claimed repo.FinancialCommandExecution
	var owned bool
	var unresolvedErr error
	leaseToken := uuid.New()
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			ensured, ensureErr := store.Ensure(ctx, tx, repo.FinancialCommandExecution{
				CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
				ImmutableInput: rawIntent, CreatedAt: executionTime(req.Clock),
			})
			if ensureErr != nil {
				return ensureErr
			}

			claimed = ensured
			if ensured.CommandID != req.CommandID || ensured.Operation != req.Operation || ensured.Fingerprint != fingerprint {
				return cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
			}

			if ensured.Status == repo.FinancialCommandSucceeded {
				return nil
			}

			now := executionTime(req.Clock)
			if ensured.LeaseUntil != nil && ensured.LeaseUntil.After(now) {
				return nil
			}

			if req.Policy == NeverReplayAmbiguous &&
				(ensured.Status == repo.FinancialCommandUnresolved || ensured.Status == repo.FinancialCommandDispatching) {
				if markErr := store.MarkUnresolved(
					ctx,
					tx,
					req.CommandID,
					0,
					nil,
					now,
				); markErr != nil {
					return markErr
				}

				// Commit the unresolved outcome before returning the application error.
				unresolvedErr = cerr.ServiceUnavailable(fmt.Errorf("%s: settlement command remains unresolved", op))
				return nil
			}

			row, claimedNow, claimErr := store.Claim(
				ctx,
				tx,
				req.CommandID,
				leaseToken,
				now,
				lease,
			)
			if claimErr != nil {
				return claimErr
			}

			claimed, owned = row, claimedNow
			if !owned {
				return nil
			}

			return store.MarkDispatching(
				ctx,
				tx,
				req.CommandID,
				row.Generation,
				leaseToken,
				now,
			)
		})
	})
	if err != nil {
		return zero, err
	}

	if unresolvedErr != nil {
		return zero, unresolvedErr
	}

	if claimed.Status == repo.FinancialCommandSucceeded && len(claimed.Result) > 0 {
		return decodeExecutionResult[T](claimed.Result)
	}

	if !owned {
		return zero, cerr.ServiceUnavailable(ErrExecutionInProgress)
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
