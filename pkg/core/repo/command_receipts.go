package repo

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// CommandReceipt records a first committed result independently of current state.
type CommandReceipt struct {
	ID          uuid.UUID       `db:"command_id"`
	Operation   string          `db:"operation"`
	Fingerprint string          `db:"fingerprint"`
	Result      json.RawMessage `db:"result"`
}

// CommandReceipts scopes successful replays and mutations to the caller's
// transaction. Read is a preflight only; mutations must recheck after Lock.
type CommandReceipts interface {
	Read(context.Context, Conn, uuid.UUID) (CommandReceipt, error)
	Lock(context.Context, Tx, uuid.UUID) error
	Get(context.Context, Tx, uuid.UUID) (CommandReceipt, error)
	Insert(context.Context, Tx, CommandReceipt) error
}
