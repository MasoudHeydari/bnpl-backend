package financialcommandexecutionrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repo persists financial command execution rows.
type Repo struct{}

var _ repo.FinancialCommandExecutions = (*Repo)(nil)

// New constructs the durable execution repository.
func New() *Repo { return &Repo{} }

const executionColumns = `command_id, operation, fingerprint, immutable_input, status,
	generation, lease_token, lease_until, result, dispatch_tokens, evidence, conflict_evidence, created_at, updated_at`

// Ensure persists the immutable command identity, or returns the stored row when
// the same command_id is retried with the same operation and fingerprint.
func (r *Repo) Ensure(ctx context.Context, tx repo.Tx, row repo.FinancialCommandExecution) (repo.FinancialCommandExecution, error) {
	const op = "financialcommandexecutionrp.Repo.Ensure"

	stored, err := r.Lock(ctx, tx, row.CommandID)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		const insert = `
INSERT INTO financial_command_executions (
	command_id, operation, fingerprint, immutable_input, status, generation, created_at, updated_at
) VALUES ($1, $2, $3, $4::jsonb, 'pending', 0, $5, $5)
ON CONFLICT (command_id) DO NOTHING
RETURNING ` + executionColumns

		stored, err = postgres.QueryOne[repo.FinancialCommandExecution](
			ctx,
			postgres.MustTx(tx),
			op,
			insert,
			row.CommandID,
			row.Operation,
			row.Fingerprint,
			string(row.ImmutableInput),
			row.CreatedAt.UTC(),
		)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			// Another transaction inserted the same identity after our read.
			stored, err = r.Lock(ctx, tx, row.CommandID)
		}
	}

	if err != nil {
		return repo.FinancialCommandExecution{}, err
	}

	if stored.Operation != row.Operation || stored.Fingerprint != row.Fingerprint {
		return repo.FinancialCommandExecution{}, cerr.IdempotencyConflict(fmt.Errorf("%s: command_id was already used for a different command", op))
	}

	return stored, nil
}

// Lock loads a financial command execution row for update.
func (r *Repo) Lock(ctx context.Context, tx repo.Tx, id uuid.UUID) (repo.FinancialCommandExecution, error) {
	const query = `SELECT ` + executionColumns + `
FROM financial_command_executions
WHERE command_id = $1
FOR UPDATE`

	return postgres.QueryOne[repo.FinancialCommandExecution](
		ctx,
		postgres.MustTx(tx),
		"lock financial command execution",
		query,
		id,
	)
}

// Claim takes a durable lease when the command is not succeeded and no other
// unexpired owner holds the row. The boolean is true only for the winning worker.
func (r *Repo) Claim(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	leaseToken uuid.UUID,
	now time.Time,
	lease time.Duration,
) (repo.FinancialCommandExecution, bool, error) {
	const op = "financialcommandexecutionrp.Repo.Claim"

	until := now.UTC().Add(lease)
	const claim = `
UPDATE financial_command_executions
SET generation = generation + 1,
    lease_token = $2,
    lease_until = $3,
    updated_at = $4
WHERE command_id = $1
  AND status <> 'succeeded'
  AND conflict_evidence IS NULL
  AND (lease_until IS NULL OR lease_until <= $4 OR lease_token = $2)
RETURNING ` + executionColumns

	claimed, err := postgres.QueryOne[repo.FinancialCommandExecution](
		ctx,
		postgres.MustTx(tx),
		op,
		claim,
		id,
		leaseToken,
		until,
		now.UTC(),
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		stored, lockErr := r.Lock(ctx, tx, id)
		return stored, false, lockErr
	}

	if err != nil {
		return repo.FinancialCommandExecution{}, false, fmt.Errorf("%s: claim execution lease: %w", op, err)
	}

	return claimed, true, nil
}

// MarkDispatching records that the current lease owner is about to send the
// external command. A mismatched generation or lease token is a conflict.
func (r *Repo) MarkDispatching(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	const op = "financialcommandexecutionrp.Repo.MarkDispatching"
	const statement = `
UPDATE financial_command_executions
SET status = 'dispatching', updated_at = $4,
    dispatch_tokens = dispatch_tokens || jsonb_build_object($2::bigint::text, $3::uuid::text)
WHERE command_id = $1 AND generation = $2 AND lease_token = $3 AND status IN ('pending', 'dispatching') AND conflict_evidence IS NULL`

	affected, err := postgres.MustTx(tx).Exec(ctx, statement, id, generation, leaseToken, now.UTC())
	if err != nil {
		return fmt.Errorf("%s: mark dispatching: %w", op, postgres.MapError(err))
	}

	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: execution ownership changed", op))
	}

	return nil
}

// ReconcileAuthoritativeResult locks and validates the exact dispatched identity,
// then retains the authoritative result or contradictory evidence atomically.
func (r *Repo) ReconcileAuthoritativeResult(
	ctx context.Context,
	tx repo.Tx,
	observation repo.FinancialCommandObservation,
	now time.Time,
) (bool, error) {
	const op = "financialcommandexecutionrp.Repo.ReconcileAuthoritativeResult"
	row, err := r.Lock(ctx, tx, observation.CommandID)
	if err != nil {
		return false, err
	}
	next, conflict, err := repo.ReconcileFinancialCommandObservation(row, observation, now)
	if err != nil {
		return false, err
	}
	const statement = `
UPDATE financial_command_executions
SET status = $2, result = $3::jsonb, evidence = $4::jsonb, conflict_evidence = $5::jsonb,
    lease_token = $6, lease_until = $7, updated_at = $8
WHERE command_id = $1`
	affected, err := postgres.MustTx(tx).Exec(ctx, statement, row.CommandID, next.Status,
		nullableJSON(next.Result), nullableJSON(next.Evidence), nullableJSON(next.ConflictEvidence),
		next.LeaseToken, next.LeaseUntil, next.UpdatedAt)
	if err != nil {
		return false, fmt.Errorf("%s: persist observation: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return false, cerr.Conflict(fmt.Errorf("%s: execution disappeared", op))
	}
	return conflict, nil
}

func nullableJSON(value json.RawMessage) any {
	if len(value) == 0 {
		return nil
	}
	return string(value)
}

// MarkUnresolved retains an ambiguous settlement command without resending it.
// Owner mutations require the current generation and lease token. Inspector
// mutations use a nil token and apply only to unresolved or expired rows.
func (r *Repo) MarkUnresolved(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken *uuid.UUID,
	now time.Time,
) error {
	const op = "financialcommandexecutionrp.Repo.MarkUnresolved"

	var (
		affected int64
		err      error
	)
	if leaseToken != nil {
		const owned = `
UPDATE financial_command_executions
SET status = 'unresolved',
    lease_token = NULL,
    lease_until = NULL,
    updated_at = $4
WHERE command_id = $1
  AND generation = $2
  AND lease_token = $3
  AND status <> 'succeeded'`
		affected, err = postgres.MustTx(tx).Exec(ctx, owned, id, generation, *leaseToken, now.UTC())
	} else {
		const inspect = `
UPDATE financial_command_executions
SET status = 'unresolved',
    lease_token = NULL,
    lease_until = NULL,
    updated_at = $2
WHERE command_id = $1
  AND status <> 'succeeded'
  AND (
    status = 'unresolved'
    OR (
      status IN ('pending', 'dispatching')
      AND (lease_until IS NULL OR lease_until <= $2)
    )
  )`
		affected, err = postgres.MustTx(tx).Exec(ctx, inspect, id, now.UTC())
	}

	if err != nil {
		return fmt.Errorf("%s: retain unresolved settlement state: %w", op, postgres.MapError(err))
	}

	if affected == 1 {
		return nil
	}

	stored, lockErr := r.Lock(ctx, tx, id)
	if lockErr != nil {
		return lockErr
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	if leaseToken == nil && stored.Status == repo.FinancialCommandUnresolved {
		return nil
	}

	return cerr.Conflict(fmt.Errorf("%s: execution ownership changed", op))
}

// ReleaseLease clears the current owner's lease after a retryable failure so a
// later worker can claim the same command.
func (r *Repo) ReleaseLease(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	const op = "financialcommandexecutionrp.Repo.ReleaseLease"
	const statement = `
UPDATE financial_command_executions
SET lease_token = NULL, lease_until = NULL, updated_at = $4
WHERE command_id = $1 AND generation = $2 AND lease_token = $3 AND status <> 'succeeded'`

	affected, err := postgres.MustTx(tx).Exec(ctx, statement, id, generation, leaseToken, now.UTC())
	if err != nil {
		return fmt.Errorf("%s: release execution lease: %w", op, postgres.MapError(err))
	}

	if affected == 1 {
		return nil
	}

	stored, lockErr := r.Lock(ctx, tx, id)
	if lockErr != nil {
		return lockErr
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	return cerr.Conflict(fmt.Errorf("%s: execution ownership changed", op))
}
