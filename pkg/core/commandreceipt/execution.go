package commandreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ErrFinancialEvidenceConflict denotes a durable financial integrity incident.
// A successful execution may still have such a conflict; do not dispatch or
// consume its result until the incident has been authoritatively resolved.
var ErrFinancialEvidenceConflict = errors.New("financial command evidence requires reconciliation")

// RequireNoFinancialConflict checks a previously recorded command before a
// dependent operation consumes its result. Missing records are not success.
func RequireNoFinancialConflict(ctx context.Context, pool repo.Pool, store repo.FinancialCommandExecutions, id uuid.UUID, operation string) error {
	return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return RequireNoFinancialConflictTx(ctx, tx, store, id, operation)
		})
	})
}

// RequireNoFinancialConflictTx protects a dependent transaction with the same
// execution-row lock used to persist new financial evidence.
func RequireNoFinancialConflictTx(ctx context.Context, tx repo.Tx, store repo.FinancialCommandExecutions, id uuid.UUID, operation string) error {
	row, err := store.Lock(ctx, tx, id)
	if err != nil {
		return err
	}

	if row.CommandID != id || row.Operation != operation {
		return cerr.IdempotencyConflict(fmt.Errorf("financial command identity differs"))
	}

	if row.HasFinancialConflict() {
		return cerr.Conflict(ErrFinancialEvidenceConflict)
	}

	if row.Status != repo.FinancialCommandSucceeded || len(row.Result) == 0 {
		return cerr.ServiceUnavailable(fmt.Errorf("authoritative financial command result is unavailable"))
	}

	return nil
}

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

// ExecutionPrerequisite identifies a successful command whose evidence must remain
// conflict-free when a dependent dispatch is claimed.
type ExecutionPrerequisite struct {
	CommandID uuid.UUID
	Operation string
}

// ExecutionRequest is the immutable local identity persisted before a network call.
type ExecutionRequest struct {
	CommandID    uuid.UUID
	Operation    string
	Intent       any
	Policy       ReplayPolicy
	Clock        clock.Clock
	Lease        time.Duration
	Prerequisite *ExecutionPrerequisite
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
	return RunExclusiveWithEvidence(ctx, pool, store, req, send, nil)
}

// RunExclusiveWithEvidence durably retains validated facts from incomplete
// responses, without treating them as successful command results.
func RunExclusiveWithEvidence[T any](
	ctx context.Context,
	pool repo.Pool,
	store repo.FinancialCommandExecutions,
	req ExecutionRequest,
	send func(context.Context) (T, error),
	evidence func(T) map[string]any,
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
			if req.Prerequisite != nil {
				if req.Prerequisite.CommandID == req.CommandID {
					return cerr.InvalidArgument(fmt.Errorf("financial command cannot depend on itself"))
				}

				guardErr := RequireNoFinancialConflictTx(ctx, tx, store, req.Prerequisite.CommandID, req.Prerequisite.Operation)
				if guardErr != nil {
					return guardErr
				}
			}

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

			if ensured.HasFinancialConflict() {
				return cerr.Conflict(ErrFinancialEvidenceConflict)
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

	if claimed.HasFinancialConflict() {
		return zero, cerr.Conflict(ErrFinancialEvidenceConflict)
	}

	if claimed.Status == repo.FinancialCommandSucceeded && len(claimed.Result) > 0 {
		return decodeExecutionResult[T](claimed.Result)
	}

	if !owned {
		return zero, cerr.ServiceUnavailable(ErrExecutionInProgress)
	}

	result, sendErr := send(ctx)
	var facts json.RawMessage
	if evidence != nil {
		if observed := evidence(result); len(observed) != 0 {
			facts, err = json.Marshal(observed)
			if err != nil {
				return zero, fmt.Errorf("%s: encode authoritative evidence: %w", op, err)
			}
		}
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if sendErr != nil && len(facts) == 0 {
		finishedAt := executionTime(req.Clock)
		persistErr := pool.Conn(persistCtx, func(ctx context.Context, conn repo.Conn) error {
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

	var encoded json.RawMessage
	if sendErr == nil {
		encoded, err = json.Marshal(result)
		if err != nil {
			return zero, fmt.Errorf("%s: encode authoritative result: %w", op, err)
		}
	}

	finishedAt := executionTime(req.Clock)
	var conflict bool
	err = pool.Conn(persistCtx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var reconcileErr error
			conflict, reconcileErr = store.ReconcileAuthoritativeResult(ctx, tx, repo.FinancialCommandObservation{
				CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
				Generation: claimed.Generation, LeaseToken: leaseToken, Result: encoded, Evidence: facts,
			}, finishedAt)
			return reconcileErr
		})
	})
	if err != nil {
		if sendErr != nil {
			return zero, errors.Join(sendErr, err)
		}
		if conflict {
			return zero, fmt.Errorf("%s: persist conflicting evidence: %w", op, err)
		}
		stored, found, readErr := readSucceededResult[T](persistCtx, pool, store, req.CommandID, req.Operation, fingerprint)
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
	if conflict {
		return zero, cerr.Conflict(ErrFinancialEvidenceConflict)
	}
	if sendErr != nil {
		return zero, sendErr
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

	if stored.HasFinancialConflict() {
		return zero, false, cerr.Conflict(ErrFinancialEvidenceConflict)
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
	return repo.FinancialCommandResultsEqual(stored, incoming)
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
