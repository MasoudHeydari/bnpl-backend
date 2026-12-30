package commandreceipt

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MemoryExecutions is an in-process execution store for unit tests. Production
// composition must use the PostgreSQL implementation.
type MemoryExecutions struct {
	mu   sync.Mutex
	rows map[uuid.UUID]repo.FinancialCommandExecution
}

// NewMemoryExecutions constructs an empty in-memory execution store.
func NewMemoryExecutions() *MemoryExecutions {
	return &MemoryExecutions{rows: map[uuid.UUID]repo.FinancialCommandExecution{}}
}

func (m *MemoryExecutions) Ensure(_ context.Context, _ repo.Tx, row repo.FinancialCommandExecution) (repo.FinancialCommandExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if stored, ok := m.rows[row.CommandID]; ok {
		if stored.Operation != row.Operation || stored.Fingerprint != row.Fingerprint {
			return repo.FinancialCommandExecution{}, cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
		}

		return cloneExecution(stored), nil
	}

	row.Status = repo.FinancialCommandPending
	row.UpdatedAt = row.CreatedAt
	m.rows[row.CommandID] = cloneExecution(row)
	return cloneExecution(row), nil
}

func (m *MemoryExecutions) Lock(_ context.Context, _ repo.Tx, id uuid.UUID) (repo.FinancialCommandExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[id]
	if !ok {
		return repo.FinancialCommandExecution{}, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	return cloneExecution(stored), nil
}

func (m *MemoryExecutions) ListRecoverableCheckoutSepExecutions(context.Context, repo.Tx, time.Time, int, int) ([]repo.FinancialCommandExecution, error) {
	return nil, fmt.Errorf("checkout command recovery requires the PostgreSQL attempt-attachment fixture")
}

func (m *MemoryExecutions) ReadCheckoutSepAdmissionExecutions(ctx context.Context, _ repo.Conn, predecessor model.PaymentAttemptID) ([]repo.FinancialCommandExecution, error) {
	return m.ListCheckoutSepAdmissionExecutions(ctx, nil, predecessor)
}

func (m *MemoryExecutions) ListCheckoutSepAdmissionExecutions(_ context.Context, _ repo.Tx, predecessor model.PaymentAttemptID) ([]repo.FinancialCommandExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []repo.FinancialCommandExecution
	for _, row := range m.rows {
		if row.Operation != CheckoutSepRetryAdmissionOperation {
			continue
		}
		var intent CheckoutSepRetryIntent
		if err := json.Unmarshal(row.ImmutableInput, &intent); err != nil {
			return nil, err
		}
		if intent.PredecessorID == predecessor {
			rows = append(rows, cloneExecution(row))
		}
	}
	return rows, nil
}

func (m *MemoryExecutions) Claim(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	leaseToken uuid.UUID,
	now time.Time,
	lease time.Duration,
) (repo.FinancialCommandExecution, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[id]
	if !ok {
		return repo.FinancialCommandExecution{}, false, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded || stored.HasFinancialConflict() {
		return cloneExecution(stored), false, nil
	}

	if stored.LeaseUntil != nil && stored.LeaseUntil.After(now.UTC()) &&
		(stored.LeaseToken == nil || *stored.LeaseToken != leaseToken) {
		return cloneExecution(stored), false, nil
	}

	until := now.UTC().Add(lease)
	token := leaseToken
	stored.Generation++
	stored.LeaseToken = &token
	stored.LeaseUntil = &until
	stored.UpdatedAt = now.UTC()
	m.rows[id] = stored
	return cloneExecution(stored), true, nil
}

func (m *MemoryExecutions) MarkDispatching(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[id]
	if !ok || stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != leaseToken {
		return cerr.Conflict(fmt.Errorf("execution ownership changed"))
	}

	if stored.HasFinancialConflict() || (stored.Status != repo.FinancialCommandPending && stored.Status != repo.FinancialCommandDispatching) {
		return cerr.Conflict(fmt.Errorf("execution ownership changed"))
	}

	tokens, err := repo.DispatchTokensWith(stored.DispatchTokens, generation, leaseToken)
	if err != nil {
		return err
	}
	stored.DispatchTokens = tokens
	stored.Status = repo.FinancialCommandDispatching
	stored.UpdatedAt = now.UTC()
	m.rows[id] = stored
	return nil
}

func (m *MemoryExecutions) ReconcileAuthoritativeResult(
	_ context.Context,
	_ repo.Tx,
	observation repo.FinancialCommandObservation,
	now time.Time,
) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[observation.CommandID]
	if !ok {
		return false, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}
	next, conflict, err := repo.ReconcileFinancialCommandObservation(stored, observation, now)
	if err != nil {
		return false, err
	}
	m.rows[observation.CommandID] = next
	return conflict, nil
}

func (m *MemoryExecutions) MarkUnresolved(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken *uuid.UUID,
	now time.Time,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[id]
	if !ok {
		return cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	if leaseToken != nil {
		if stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != *leaseToken {
			return cerr.Conflict(fmt.Errorf("execution ownership changed"))
		}
	} else if stored.Status != repo.FinancialCommandUnresolved {
		expired := stored.LeaseUntil == nil || !stored.LeaseUntil.After(now.UTC())
		if (stored.Status != repo.FinancialCommandPending && stored.Status != repo.FinancialCommandDispatching) || !expired {
			return cerr.Conflict(fmt.Errorf("execution ownership changed"))
		}
	}

	stored.Status = repo.FinancialCommandUnresolved
	stored.LeaseToken = nil
	stored.LeaseUntil = nil
	stored.UpdatedAt = now.UTC()
	m.rows[id] = stored
	return nil
}

func (m *MemoryExecutions) ReleaseLease(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, ok := m.rows[id]
	if !ok {
		return cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	if stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != leaseToken {
		return cerr.Conflict(fmt.Errorf("execution ownership changed"))
	}

	stored.LeaseToken = nil
	stored.LeaseUntil = nil
	stored.UpdatedAt = now.UTC()
	m.rows[id] = stored
	return nil
}

func (m *MemoryExecutions) snapshot() map[uuid.UUID]repo.FinancialCommandExecution {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make(map[uuid.UUID]repo.FinancialCommandExecution, len(m.rows))
	for id, row := range m.rows {
		out[id] = cloneExecution(row)
	}

	return out
}

func (m *MemoryExecutions) restore(rows map[uuid.UUID]repo.FinancialCommandExecution) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = rows
}

func cloneExecution(row repo.FinancialCommandExecution) repo.FinancialCommandExecution {
	out := row
	out.DispatchTokens = append(json.RawMessage(nil), row.DispatchTokens...)
	out.Evidence = append(json.RawMessage(nil), row.Evidence...)
	out.ConflictEvidence = append(json.RawMessage(nil), row.ConflictEvidence...)
	if row.LeaseToken != nil {
		token := *row.LeaseToken
		out.LeaseToken = &token
	}

	if row.LeaseUntil != nil {
		until := *row.LeaseUntil
		out.LeaseUntil = &until
	}

	if row.Result != nil {
		out.Result = append(json.RawMessage(nil), row.Result...)
	}

	if row.ImmutableInput != nil {
		out.ImmutableInput = append(json.RawMessage(nil), row.ImmutableInput...)
	}

	return out
}

func (m *MemoryExecutions) ListCollectionSepExecutions(context.Context, repo.Tx, uuid.UUID) ([]repo.FinancialCommandExecution, error) {
	return nil, nil
}

func (m *MemoryExecutions) ListRecoverableCollectionSepExecutions(context.Context, repo.Tx, time.Time, int, int) ([]repo.FinancialCommandExecution, error) {
	return nil, nil
}
