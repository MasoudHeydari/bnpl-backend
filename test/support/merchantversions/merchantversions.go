// Package merchantversions provides a deterministic version-floor test double.
package merchantversions

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Store mirrors version comparisons for unit tests; PostgreSQL locking and
// rollback semantics are tested separately against the real repository.
type Store struct {
	mu   sync.Mutex
	rows map[key]row
}

type key struct {
	merchant      model.ExternalMerchantID
	outlet        model.ExternalOutletID
	participation bool
}

type row struct {
	version, eventVersion, referenceVersion int64
	fingerprint                             string
	referenceFingerprint                    string
	request                                 model.MerchantParticipationRequestID
}

// New constructs an empty version-floor test double.
func New() *Store { return &Store{rows: make(map[key]row)} }

// Tx binds this in-memory fixture to the test transaction.
func (s *Store) Tx(repo.Tx) repo.MerchantReferenceVersionTxQueryer { return s }

// OfficialMerchantFloor returns only an observed official Merchant version.
func (s *Store) OfficialMerchantFloor(_ context.Context, merchantID model.ExternalMerchantID) (*int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.rows[key{merchant: merchantID}].referenceVersion
	if version == 0 {
		return nil, nil
	}

	return &version, nil
}

// Observe returns the maximum version and detects contradictory events.
func (s *Store) Observe(_ context.Context, observation repo.MerchantReferenceVersion) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key{merchant: observation.MerchantID, outlet: observation.OutletID, participation: observation.Participation}
	r := s.rows[k]
	if !r.request.IsZero() && !observation.RequestID.IsZero() && r.request != observation.RequestID {
		return 0, repo.ErrMerchantReferenceConflict
	}

	if observation.EventFingerprint != "" && observation.Version == r.eventVersion && r.fingerprint != observation.EventFingerprint {
		return 0, repo.ErrMerchantReferenceConflict
	}

	if observation.Version > r.eventVersion && observation.EventFingerprint != "" {
		r.eventVersion = observation.Version
		r.fingerprint = observation.EventFingerprint
	}

	if !observation.RequestID.IsZero() {
		r.request = observation.RequestID
	}

	if observation.ReferenceFingerprint != "" {
		if observation.Version == r.referenceVersion && observation.ReferenceFingerprint != r.referenceFingerprint {
			return 0, repo.ErrMerchantReferenceConflict
		}

		if observation.Version > r.referenceVersion {
			r.referenceVersion = observation.Version
			r.referenceFingerprint = observation.ReferenceFingerprint
		}
	}

	if observation.EventFingerprint == "" {
		r.version = max(r.version, observation.Version)
	}

	s.rows[k] = r
	return r.version, nil
}

// ClaimDueSync has no scheduled accounts in the admission test fixture.
func (s *Store) ClaimDueSync(context.Context, time.Time, time.Time) (model.ExternalMerchantID, error) {
	return model.ExternalMerchantID{}, cerr.ResourceNotFound(fmt.Errorf("no scheduled accounts"))
}
