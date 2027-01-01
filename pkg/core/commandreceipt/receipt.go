package commandreceipt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Fingerprint hashes canonical JSON. The caller must include the authenticated
// actor and every business input (including target) and must not log the payload.
func Fingerprint(input any) (string, error) {
	const op = "commandreceipt.Fingerprint"

	raw, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("%s: encode command fingerprint: %w", op, err)
	}

	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:]), nil
}

// Decode checks that the original operation and intent match before decoding.
func Decode[T any](receipt repo.CommandReceipt, operation, fingerprint string) (T, error) {
	const op = "commandreceipt.Decode"

	var out T
	if receipt.Operation != operation || receipt.Fingerprint != fingerprint {
		return out, cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
	}

	if err := json.Unmarshal(receipt.Result, &out); err != nil {
		return out, fmt.Errorf("%s: decode committed command result: %w", op, err)
	}

	return out, nil
}

// Save writes the exact result. Call it in the same transaction as the mutation
// after acquiring the command lock; a failure must abort that transaction.
func Save[T any](ctx context.Context, store repo.CommandReceipts, tx repo.Tx, id uuid.UUID, operation, fingerprint string, result T) error {
	const op = "commandreceipt.Save"

	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("%s: encode command result: %w", op, err)
	}

	return store.Insert(ctx, tx, repo.CommandReceipt{ID: id, Operation: operation, Fingerprint: fingerprint, Result: raw})
}

// Run replays a committed operation or records the exact result atomically with
// a mutation. The command lock precedes domain locks. Failure is not a receipt.
func Run[T any](
	ctx context.Context,
	store repo.CommandReceipts,
	tx repo.Tx,
	id uuid.UUID,
	operation string,
	intent any,
	mutate func() (T, error),
) (T, error) {
	var zero T
	if id == uuid.Nil {
		return zero, cerr.InvalidArgument(fmt.Errorf("command_id is required"))
	}

	fingerprint, err := Fingerprint(intent)
	if err != nil {
		return zero, err
	}

	if err := store.Lock(ctx, tx, id); err != nil {
		return zero, err
	}

	saved, err := store.Get(ctx, tx, id)
	if err == nil {
		return Decode[T](saved, operation, fingerprint)
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return zero, err
	}

	result, err := mutate()
	if err != nil {
		return zero, err
	}

	if err := Save(
		ctx,
		store,
		tx,
		id,
		operation,
		fingerprint,
		result,
	); err != nil {
		return zero, err
	}

	return result, nil
}

// Read looks up a completed command before costly preparation. It never authorizes
// replay: authenticate the actor first and recheck with Run in the command transaction.
func Read[T any](ctx context.Context, pool repo.Pool, store repo.CommandReceipts, id uuid.UUID, operation string, intent any) (out T, found bool, err error) {
	fingerprint, err := Fingerprint(intent)
	if err != nil {
		return out, false, err
	}

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		row, readErr := store.Read(ctx, conn, id)
		if cerr.IsCode(readErr, cerr.CodeResourceNotFound) {
			return nil
		}

		if readErr != nil {
			return readErr
		}

		out, readErr = Decode[T](row, operation, fingerprint)
		found = readErr == nil
		return readErr
	})
	return out, found, err
}

// RunInPool opens the command transaction and indicates whether it replayed.
// The stored response is not changed by the caller's replay marker.
func RunInPool[T any](ctx context.Context, pool repo.Pool, store repo.CommandReceipts, id uuid.UUID,
	operation string, intent any, mutate func(context.Context, repo.Tx) (T, error),
) (out T, replayed bool, err error) {
	replayed = true
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var runErr error

			out, runErr = Run(
				ctx,
				store,
				tx,
				id,
				operation,
				intent,
				func() (T, error) {
					replayed = false
					return mutate(ctx, tx)
				},
			)
			return runErr
		})
	})
	if err != nil {
		var zero T
		return zero, false, err
	}

	return out, replayed, nil
}
