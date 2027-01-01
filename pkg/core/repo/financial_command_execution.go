package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// FinancialCommandExecution is the durable exclusive-execution record for one
// Financial Core command identity. It is not a successful receipt.
type FinancialCommandExecution struct {
	CommandID        uuid.UUID       `db:"command_id"`
	Operation        string          `db:"operation"`
	Fingerprint      string          `db:"fingerprint"`
	ImmutableInput   json.RawMessage `db:"immutable_input"`
	Status           string          `db:"status"`
	Generation       int64           `db:"generation"`
	LeaseToken       *uuid.UUID      `db:"lease_token"`
	LeaseUntil       *time.Time      `db:"lease_until"`
	Result           json.RawMessage `db:"result"`
	DispatchTokens   json.RawMessage `db:"dispatch_tokens"`
	Evidence         json.RawMessage `db:"evidence"`
	ConflictEvidence json.RawMessage `db:"conflict_evidence"`
	CreatedAt        time.Time       `db:"created_at"`
	UpdatedAt        time.Time       `db:"updated_at"`
}

// HasFinancialConflict reports a durable, unresolved integrity incident independently of execution status.
func (r FinancialCommandExecution) HasFinancialConflict() bool {
	return len(r.ConflictEvidence) != 0
}

const (
	// FinancialCommandPending means identity is stored and dispatch has not started.
	FinancialCommandPending = "pending"
	// FinancialCommandDispatching means a worker started the external call.
	FinancialCommandDispatching = "dispatching"
	// FinancialCommandSucceeded means an authoritative local result is stored.
	FinancialCommandSucceeded = "succeeded"
	// FinancialCommandUnresolved means an ambiguous settlement outcome is retained.
	FinancialCommandUnresolved = "unresolved"
)

// FinancialCommandExecutions coordinates exclusive execution across processes.
// Network calls must happen outside any transaction or row lock.
type FinancialCommandExecutions interface {
	Ensure(context.Context, Tx, FinancialCommandExecution) (FinancialCommandExecution, error)
	Lock(context.Context, Tx, uuid.UUID) (FinancialCommandExecution, error)
	// ListCheckoutSepAdmissionExecutions reads the immutable admission
	// history under a caller-owned checkout predecessor fence. It does not
	// lock journal rows in the opposite order from RunExclusive.
	ListCheckoutSepAdmissionExecutions(context.Context, Tx, model.PaymentAttemptID) ([]FinancialCommandExecution, error)
	// ReadCheckoutSepAdmissionExecutions observes the same history without
	// taking a transaction or authorizing any dispatch.
	ReadCheckoutSepAdmissionExecutions(context.Context, Conn, model.PaymentAttemptID) ([]FinancialCommandExecution, error)
	// ListRecoverableCheckoutSepExecutions selects only already-dispatched
	// commands or committed receipts that still need local handle attachment.
	// Claim/RunExclusive owns the actual dispatch lease.
	ListRecoverableCheckoutSepExecutions(context.Context, Tx, time.Time, int, int) ([]FinancialCommandExecution, error)
	// ListCollectionSepExecutions reads the exact command history for one batch.
	ListCollectionSepExecutions(context.Context, Tx, uuid.UUID) ([]FinancialCommandExecution, error)
	ListRecoverableCollectionSepExecutions(context.Context, Tx, time.Time, int, int) ([]FinancialCommandExecution, error)
	Claim(context.Context, Tx, uuid.UUID, uuid.UUID, time.Time, time.Duration) (FinancialCommandExecution, bool, error)
	MarkDispatching(context.Context, Tx, uuid.UUID, int64, uuid.UUID, time.Time) error
	// ReconcileAuthoritativeResult validates the dispatched identity and records
	// financial evidence. A true conflict is persisted and must be committed
	// before the caller returns a semantic conflict.
	ReconcileAuthoritativeResult(context.Context, Tx, FinancialCommandObservation, time.Time) (bool, error)
	// MarkUnresolved retains an ambiguous command. A non-nil lease token fences
	// the mutation to the current owner. A nil token is an inspector transition
	// that applies only when the command is already unresolved or its lease has
	// expired.
	MarkUnresolved(context.Context, Tx, uuid.UUID, int64, *uuid.UUID, time.Time) error
	ReleaseLease(context.Context, Tx, uuid.UUID, int64, uuid.UUID, time.Time) error
}
