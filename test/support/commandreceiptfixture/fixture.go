// Package commandreceiptfixture provides an in-memory receipt adapter for unit tests.
// Atomicity and locking are exercised independently by the PostgreSQL tests.
package commandreceiptfixture

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Store holds fixture receipts without database I/O.
type Store struct {
	mu   sync.Mutex
	rows map[uuid.UUID]repo.CommandReceipt
}

// New returns an empty receipt fixture.
func New() *Store { return &Store{rows: make(map[uuid.UUID]repo.CommandReceipt)} }

// Lock is a no-op; integration coverage exercises the real transaction fence.
func (*Store) Lock(context.Context, repo.Tx, uuid.UUID) error { return nil }

// Get reads the command receipt.
func (s *Store) Get(_ context.Context, _ repo.Tx, id uuid.UUID) (repo.CommandReceipt, error) {
	return s.read(id)
}

// Read reads the command receipt outside a transaction.
func (s *Store) Read(_ context.Context, _ repo.Conn, id uuid.UUID) (repo.CommandReceipt, error) {
	return s.read(id)
}
func (s *Store) read(id uuid.UUID) (repo.CommandReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, ok := s.rows[id]
	if !ok {
		return result, cerr.ResourceNotFound(fmt.Errorf("command receipt not found"))
	}

	return result, nil
}

// Insert stores the first receipt and rejects duplicates.
func (s *Store) Insert(_ context.Context, _ repo.Tx, row repo.CommandReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rows[row.ID]; ok {
		return cerr.IdempotencyConflict(fmt.Errorf("command receipt already exists"))
	}

	s.rows[row.ID] = row
	return nil
}
