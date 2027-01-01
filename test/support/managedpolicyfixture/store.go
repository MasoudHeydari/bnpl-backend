package managedpolicyfixture

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Store is an in-memory repo.ManagedPolicy that serves seeded published
// versions and assignments. Methods the Runtime does not use panic through the
// embedded nil interface, which flags an unexpected dependency in a test.
type Store struct {
	mu         sync.Mutex
	revision   int64
	candidates []model.ManagedPolicyCandidate
	versions   map[versionKey]model.ManagedPolicyVersion
	reasons    []model.DecisionReason
}

type versionKey struct {
	family  string
	version int
	policy  uuid.UUID
}

// NewStore returns an empty store. With no assignments every Runtime.Resolve
// fails closed, exactly like a deployment without a configured policy.
func NewStore() *Store {
	return &Store{revision: 1, versions: make(map[versionKey]model.ManagedPolicyVersion)}
}

// Add seeds one published version and its assignment.
func (s *Store) Add(c Candidate) error {
	const op = "managedpolicyfixture.Store.Add"

	c, err := c.normalize()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.revision++
	s.candidates = append(s.candidates, model.ManagedPolicyCandidate{
		ManagedPolicyAssignment: model.ManagedPolicyAssignment{
			ID:            uuid.New(),
			Family:        c.Family,
			PolicyID:      c.PolicyID,
			PolicyVersion: c.Version,
			Scope:         c.Scope,
			SubjectID:     c.SubjectID,
			Priority:      c.Priority,
			ValidFrom:     c.ValidFrom,
		},
		SchemaVersion:    c.SchemaVersion,
		EvaluatorVersion: c.EvaluatorVersion,
		Configuration:    append(json.RawMessage(nil), c.Configuration...),
		Conditions:       json.RawMessage("null"),
	})

	// Only managed UUID identities have an exact-version historical record;
	// compiled identities are resolved through explicit legacy registries.
	id, parseErr := uuid.Parse(c.PolicyID)
	version, atoiErr := strconv.Atoi(c.Version)

	if parseErr == nil && atoiErr == nil {
		s.versions[versionKey{family: c.Family, version: version, policy: id}] = model.ManagedPolicyVersion{
			ID:               uuid.New(),
			PolicyID:         id,
			Version:          version,
			SchemaVersion:    c.SchemaVersion,
			EvaluatorVersion: c.EvaluatorVersion,
			Configuration:    append(json.RawMessage(nil), c.Configuration...),
			Conditions:       json.RawMessage("null"),
		}
	}

	return nil
}

// Reasons returns the decision evidence recorded through the Runtime.
func (s *Store) Reasons() []model.DecisionReason {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]model.DecisionReason(nil), s.reasons...)
}

// Conn implements repo.ManagedPolicy.
func (s *Store) Conn(repo.Conn) repo.ManagedPolicyReader { return reader{s: s} }

// Tx implements repo.ManagedPolicy.
func (s *Store) Tx(repo.Tx) repo.ManagedPolicyTx { return txQueryer{s: s} }

func (s *Store) runtimeRevision() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.revision
}

func (s *Store) runtimeCandidates(family, scopeType, scopeID string, now time.Time) []model.ManagedPolicyCandidate {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []model.ManagedPolicyCandidate

	for _, c := range s.candidates {
		if c.Family != family || c.Scope != scopeType || c.SubjectID != scopeID {
			continue
		}

		if c.ValidUntil != nil && !c.ValidUntil.After(now) {
			continue
		}

		out = append(out, c)
	}

	return out
}

func (s *Store) publishedVersion(family string, id uuid.UUID, version int) (model.ManagedPolicyVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	v, ok := s.versions[versionKey{family: family, version: version, policy: id}]
	if !ok {
		return model.ManagedPolicyVersion{}, fmt.Errorf("managedpolicyfixture: published version %s/%s/%d not seeded", family, id, version)
	}

	return v, nil
}

type reader struct {
	repo.ManagedPolicyReader
	s *Store
}

func (r reader) RuntimeRevision(context.Context, string) (int64, error) {
	return r.s.runtimeRevision(), nil
}

func (r reader) RuntimeCandidates(_ context.Context, family, scopeType, scopeID string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	return r.s.runtimeCandidates(family, scopeType, scopeID, now), nil
}

func (r reader) Candidates(_ context.Context, family, scopeType, scopeID string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	return r.s.runtimeCandidates(family, scopeType, scopeID, now), nil
}

func (r reader) OwnerGroup(context.Context, model.CreditOwnerID) (string, error) { return "", nil }

func (r reader) ScopeExists(context.Context, string, string) (bool, error) { return true, nil }

func (r reader) GetPublishedVersion(_ context.Context, family string, id uuid.UUID, version int) (model.ManagedPolicyVersion, error) {
	return r.s.publishedVersion(family, id, version)
}

type txQueryer struct {
	repo.ManagedPolicyTx
	s *Store
}

func (q txQueryer) LockFamily(context.Context, string, bool) error { return nil }

func (q txQueryer) LockMembershipConfiguration(context.Context) error { return nil }

func (q txQueryer) RuntimeRevision(ctx context.Context, family string) (int64, error) {
	return reader{s: q.s}.RuntimeRevision(ctx, family)
}

func (q txQueryer) RuntimeCandidates(ctx context.Context, family, scopeType, scopeID string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	return reader{s: q.s}.RuntimeCandidates(ctx, family, scopeType, scopeID, now)
}

func (q txQueryer) Candidates(ctx context.Context, family, scopeType, scopeID string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	return reader{s: q.s}.Candidates(ctx, family, scopeType, scopeID, now)
}

func (q txQueryer) OwnerGroup(ctx context.Context, owner model.CreditOwnerID) (string, error) {
	return reader{s: q.s}.OwnerGroup(ctx, owner)
}

func (q txQueryer) ScopeExists(ctx context.Context, scopeType, scopeID string) (bool, error) {
	return reader{s: q.s}.ScopeExists(ctx, scopeType, scopeID)
}

func (q txQueryer) GetPublishedVersion(ctx context.Context, family string, id uuid.UUID, version int) (model.ManagedPolicyVersion, error) {
	return reader{s: q.s}.GetPublishedVersion(ctx, family, id, version)
}

func (q txQueryer) InsertDecisionReason(_ context.Context, reason model.DecisionReason) error {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	q.s.reasons = append(q.s.reasons, reason)

	return nil
}

func (q txQueryer) HasPriorityConflict(context.Context, model.ManagedPolicyAssignment) (bool, error) {
	return false, nil
}

func (q txQueryer) CountOverlappingCandidates(context.Context, model.ManagedPolicyAssignment) (int, error) {
	return 0, nil
}

func (q reader) OriginalDecisionEvidence(_ context.Context, ids []model.DecisionID) ([]model.DecisionReason, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	wanted := make(map[model.DecisionID]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}

	var out []model.DecisionReason
	for _, row := range q.s.reasons {
		if wanted[row.DecisionID] && row.Sequence == 1 {
			out = append(out, row)
			delete(wanted, row.DecisionID)
		}
	}

	return out, nil
}

func (q txQueryer) OriginalDecisionEvidence(ctx context.Context, ids []model.DecisionID) ([]model.DecisionReason, error) {
	return reader{s: q.s}.OriginalDecisionEvidence(ctx, ids)
}
