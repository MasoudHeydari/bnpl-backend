package commandreceiptrp

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repo stores immutable results without a separate transaction or connection.
type Repo struct{}

var _ repo.CommandReceipts = (*Repo)(nil)

// New constructs the shared command receipt repository.
func New() *Repo { return &Repo{} }

const queryReceipt = `SELECT command_id, operation, fingerprint, result
FROM admin_command_receipts WHERE command_id=$1`

// Read looks up a completed command before external preflight, without a lock.
func (r *Repo) Read(ctx context.Context, conn repo.Conn, id uuid.UUID) (repo.CommandReceipt, error) {
	return postgres.QueryOne[repo.CommandReceipt](
		ctx,
		postgres.MustConn(conn),
		"read committed command receipt",
		queryReceipt,
		id,
	)
}

// Lock serializes the same command identity across processes and actions.
func (r *Repo) Lock(ctx context.Context, tx repo.Tx, id uuid.UUID) error {
	const op = "commandreceiptrp.Repo.Lock"

	const lockCommand = `SELECT pg_advisory_xact_lock(hashtextextended('bnpl.admin.command:' || $1::text,0))`
	if _, err := postgres.MustTx(tx).Exec(ctx, lockCommand, id); err != nil {
		return fmt.Errorf("%s: lock administrative command: %w", op, postgres.MapError(err))
	}

	return nil
}

// Get rechecks the command under its transaction lock.
func (r *Repo) Get(ctx context.Context, tx repo.Tx, id uuid.UUID) (repo.CommandReceipt, error) {
	return postgres.QueryOne[repo.CommandReceipt](
		ctx,
		postgres.MustTx(tx),
		"read locked command receipt",
		queryReceipt,
		id,
	)
}

// Insert persists the first committed result. No runtime role may update it.
func (r *Repo) Insert(ctx context.Context, tx repo.Tx, receipt repo.CommandReceipt) error {
	const op = "commandreceiptrp.Repo.Insert"

	const insertReceipt = `INSERT INTO admin_command_receipts (command_id,operation,fingerprint,result) VALUES ($1,$2,$3,$4)`
	if _, err := postgres.MustTx(tx).Exec(
		ctx,
		insertReceipt,
		receipt.ID,
		receipt.Operation,
		receipt.Fingerprint,
		receipt.Result,
	); err != nil {
		return fmt.Errorf("%s: insert administrative command receipt: %w", op, postgres.MapError(err))
	}

	return nil
}
