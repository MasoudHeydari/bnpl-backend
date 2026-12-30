package commandreceipt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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

// ErrFinancialDispatchBudgetExhausted means the durable write authorization
// budget is spent; no further sends are allowed. An authoritative late result
// may still resolve the operation.
var ErrFinancialDispatchBudgetExhausted = errors.New("financial command dispatch budget exhausted")

func dispatchBudgetReached(row repo.FinancialCommandExecution, limit int) (bool, error) {
	if limit == 0 {
		return false, nil
	}
	var tokens map[string]uuid.UUID
	if len(row.DispatchTokens) != 0 {
		if err := json.Unmarshal(row.DispatchTokens, &tokens); err != nil {
			return false, fmt.Errorf("commandreceipt.dispatchBudgetReached: decode financial dispatch history: %w", err)
		}
	}
	return len(tokens) >= limit, nil
}

func dispatchBudgetError() error {
	return cerr.ServiceUnavailable(ErrFinancialDispatchBudgetExhausted)
}

// ErrFinancialEvidenceConflict denotes a durable financial integrity incident.
// A successful execution may still have such a conflict; do not dispatch or
// consume its result until the incident has been authoritatively resolved.
var ErrFinancialEvidenceConflict = errors.New("financial command evidence requires reconciliation")

// ErrFinancialResultPending is missing authoritative command completion, distinct
// from infrastructure failure or incompatible evidence.
var ErrFinancialResultPending = errors.New("authoritative financial command result is unavailable")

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
	_, err := SuccessfulFinancialExecutionTx(ctx, tx, store, id, operation)
	return err
}

// SuccessfulFinancialExecutionTx locks and returns the authoritative execution
// for a dependent domain mutation that must also compare immutable evidence.
func SuccessfulFinancialExecutionTx(
	ctx context.Context,
	tx repo.Tx,
	store repo.FinancialCommandExecutions,
	id uuid.UUID,
	operation string,
) (repo.FinancialCommandExecution, error) {
	row, err := store.Lock(ctx, tx, id)
	if err != nil {
		return repo.FinancialCommandExecution{}, err
	}

	if err := requireSuccessfulExecution(row, id, operation); err != nil {
		return repo.FinancialCommandExecution{}, err
	}

	return row, nil
}

func requireSuccessfulExecution(row repo.FinancialCommandExecution, id uuid.UUID, operation string) error {
	if row.CommandID != id || row.Operation != operation {
		return cerr.IdempotencyConflict(fmt.Errorf("financial command identity differs"))
	}

	if row.HasFinancialConflict() {
		return cerr.Conflict(ErrFinancialEvidenceConflict)
	}

	if row.Status != repo.FinancialCommandSucceeded || len(row.Result) == 0 {
		return cerr.ServiceUnavailable(ErrFinancialResultPending)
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

// ExecutionPrerequisite identifies a successful financial operation. Validate
// binds its immutable input and result to the dependent operation's domain
// identity. A successful operation of the same kind alone is insufficient.
// Validate must be pure: no repository or network calls under the row lock.
type ExecutionPrerequisite struct {
	CommandID uuid.UUID
	Operation string
	Validate  func(repo.FinancialCommandExecution) error
	// ConflictFenceOnly is used for a Position whose current eligibility is
	// independently proven by the official FC lookup. A local activation
	// result can be missing, but an unresolved conflict can never be ignored.
	ConflictFenceOnly bool
}

// ExecutionRequest is the immutable local identity persisted before a network call.
type ExecutionRequest struct {
	CommandID     uuid.UUID
	Operation     string
	Intent        any
	Policy        ReplayPolicy
	Clock         clock.Clock
	Lease         time.Duration
	Prerequisites []ExecutionPrerequisite
	// MaxDispatches caps durable write authorizations, including the initial
	// send. A rolled-back claim or binding does not consume one. Zero preserves
	// the default policy for other financial command families.
	MaxDispatches int
	// BindDispatch persists domain bindings and command journals under the
	// validated claim transaction. An error rolls back the claim and every
	// binding. Implementations must not perform network I/O.
	BindDispatch func(context.Context, repo.Tx) error
	// PersistDispatchFailure records a caller-classified failure while the
	// exact generation/token still owns the locked execution, before releasing
	// the lease. It must not perform network I/O or assert financial success.
	PersistDispatchFailure func(context.Context, repo.Tx, error) error
}

func orderedPrerequisites(prerequisites []ExecutionPrerequisite, target uuid.UUID) ([]ExecutionPrerequisite, error) {
	const op = "commandreceipt.orderedPrerequisites"
	ordered := append([]ExecutionPrerequisite(nil), prerequisites...)
	sort.Slice(ordered, func(i, j int) bool {
		return bytes.Compare(ordered[i].CommandID[:], ordered[j].CommandID[:]) < 0
	})
	for i, prerequisite := range ordered {
		if prerequisite.CommandID == uuid.Nil || prerequisite.CommandID == target ||
			prerequisite.Operation == "" || prerequisite.Validate == nil ||
			(i > 0 && prerequisite.CommandID == ordered[i-1].CommandID) {
			return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid, duplicate, or self-referential financial prerequisite", op))
		}
	}

	return ordered, nil
}

func lockPrerequisite(ctx context.Context, tx repo.Tx, store repo.FinancialCommandExecutions, prerequisite ExecutionPrerequisite) error {
	row, err := store.Lock(ctx, tx, prerequisite.CommandID)
	if err != nil {
		return err
	}

	if prerequisite.ConflictFenceOnly {
		if row.CommandID != prerequisite.CommandID || row.Operation != prerequisite.Operation {
			return cerr.IdempotencyConflict(fmt.Errorf("financial command identity differs"))
		}

		if row.HasFinancialConflict() {
			return cerr.Conflict(ErrFinancialEvidenceConflict)
		}
	} else {
		err = requireSuccessfulExecution(row, prerequisite.CommandID, prerequisite.Operation)
		if err != nil {
			return err
		}
	}

	return prerequisite.Validate(row)
}

// RequireFinancialPrerequisites verifies cached accepted results using the same
// deterministic locking and domain checks as dispatch Claim. Historical reads
// remain available through receipt readers, not through this authorization.
func RequireFinancialPrerequisites(ctx context.Context, pool repo.Pool, store repo.FinancialCommandExecutions, prerequisites []ExecutionPrerequisite) error {
	ordered, err := orderedPrerequisites(prerequisites, uuid.Nil)
	if err != nil {
		return err
	}

	return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			for _, prerequisite := range ordered {
				err := lockPrerequisite(ctx, tx, store, prerequisite)
				if err != nil {
					return err
				}
			}

			return nil
		})
	})
}

// ensureWithPrerequisites acquires all execution rows (target included) in
// ascending UUID byte order. The target's Ensure owns its row lock; the other
// rows are locked exactly once. A failed prerequisite rolls back any insert.
func ensureWithPrerequisites(
	ctx context.Context,
	tx repo.Tx,
	store repo.FinancialCommandExecutions,
	target repo.FinancialCommandExecution,
	ordered []ExecutionPrerequisite,
) (repo.FinancialCommandExecution, error) {
	var ensured repo.FinancialCommandExecution
	targetLocked := false
	for _, prerequisite := range ordered {
		if !targetLocked && bytes.Compare(target.CommandID[:], prerequisite.CommandID[:]) < 0 {
			var err error
			ensured, err = store.Ensure(ctx, tx, target)
			if err != nil {
				return repo.FinancialCommandExecution{}, err
			}

			targetLocked = true
		}

		err := lockPrerequisite(ctx, tx, store, prerequisite)
		if err != nil {
			return repo.FinancialCommandExecution{}, err
		}
	}

	if !targetLocked {
		return store.Ensure(ctx, tx, target)
	}

	return ensured, nil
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

	if req.CommandID == uuid.Nil || req.Operation == "" || req.MaxDispatches < 0 {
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

	ordered, err := orderedPrerequisites(req.Prerequisites, req.CommandID)
	if err != nil {
		return zero, err
	}

	var claimed repo.FinancialCommandExecution
	var owned bool
	var unresolvedErr error
	leaseToken := uuid.New()
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			ensured, ensureErr := ensureWithPrerequisites(ctx, tx, store, repo.FinancialCommandExecution{
				CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
				ImmutableInput: rawIntent, CreatedAt: executionTime(req.Clock),
			}, ordered)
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

			exhausted, budgetErr := dispatchBudgetReached(ensured, req.MaxDispatches)
			if budgetErr != nil {
				return budgetErr
			}
			if exhausted {
				if markErr := store.MarkUnresolved(ctx, tx, req.CommandID, 0, nil, now); markErr != nil {
					return markErr
				}
				unresolvedErr = dispatchBudgetError()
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

			if req.BindDispatch != nil {
				if bindErr := req.BindDispatch(ctx, tx); bindErr != nil {
					return bindErr
				}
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
		var exhausted bool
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

				if req.MaxDispatches > 0 {
					row, lockErr := store.Lock(ctx, tx, req.CommandID)
					if lockErr != nil {
						return lockErr
					}
					if row.HasFinancialConflict() {
						return cerr.Conflict(ErrFinancialEvidenceConflict)
					}
					// A stale failure cannot mutate a new owner or reopen success.
					if row.Status == repo.FinancialCommandSucceeded || row.Generation != claimed.Generation ||
						row.LeaseToken == nil || *row.LeaseToken != *claimed.LeaseToken {
						return nil
					}
					var budgetErr error
					exhausted, budgetErr = dispatchBudgetReached(row, req.MaxDispatches)
					if budgetErr != nil {
						return budgetErr
					}
					if req.PersistDispatchFailure != nil {
						if failureErr := req.PersistDispatchFailure(ctx, tx, sendErr); failureErr != nil {
							return failureErr
						}
					}
					if exhausted {
						return store.MarkUnresolved(ctx, tx, req.CommandID, claimed.Generation, claimed.LeaseToken, finishedAt)
					}
					return store.ReleaseLease(ctx, tx, req.CommandID, claimed.Generation, *claimed.LeaseToken, finishedAt)
				}
				if req.PersistDispatchFailure != nil {
					row, lockErr := store.Lock(ctx, tx, req.CommandID)
					if lockErr != nil {
						return lockErr
					}

					if row.Status != repo.FinancialCommandSucceeded && row.Generation == claimed.Generation &&
						row.LeaseToken != nil && *row.LeaseToken == *claimed.LeaseToken {
						if failureErr := req.PersistDispatchFailure(ctx, tx, sendErr); failureErr != nil {
							return failureErr
						}
					}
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

		if exhausted {
			return zero, errors.Join(sendErr, dispatchBudgetError())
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
	var conflict, exhausted bool
	err = pool.Conn(persistCtx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			// Partial observations must still be retained at the last
			// authorized attempt. Only the exact owner may mark its
			// dispatch unresolved; never fence out newer valid evidence.
			finalOwnedAttempt := false
			if sendErr != nil && req.MaxDispatches > 0 {
				row, lockErr := store.Lock(ctx, tx, req.CommandID)
				if lockErr != nil {
					return lockErr
				}
				if row.Status != repo.FinancialCommandSucceeded && !row.HasFinancialConflict() &&
					row.Generation == claimed.Generation && row.LeaseToken != nil && *row.LeaseToken == leaseToken {
					var budgetErr error
					finalOwnedAttempt, budgetErr = dispatchBudgetReached(row, req.MaxDispatches)
					if budgetErr != nil {
						return budgetErr
					}
					if req.PersistDispatchFailure != nil {
						if failureErr := req.PersistDispatchFailure(ctx, tx, sendErr); failureErr != nil {
							return failureErr
						}
					}
				}
			}
			var reconcileErr error
			conflict, reconcileErr = store.ReconcileAuthoritativeResult(ctx, tx, repo.FinancialCommandObservation{
				CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint,
				Generation: claimed.Generation, LeaseToken: leaseToken, Result: encoded, Evidence: facts,
			}, finishedAt)
			if reconcileErr != nil || conflict || !finalOwnedAttempt {
				return reconcileErr
			}
			// Reconciliation releases the matching lease while holding
			// the same row lock. The inspector transition is therefore
			// fenced and commits alongside the retained partial evidence.
			if markErr := store.MarkUnresolved(ctx, tx, req.CommandID, 0, nil, finishedAt); markErr != nil {
				return markErr
			}
			exhausted = true
			return nil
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
		if exhausted {
			return zero, errors.Join(sendErr, dispatchBudgetError())
		}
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
