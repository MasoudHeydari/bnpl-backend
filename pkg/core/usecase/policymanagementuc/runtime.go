package policymanagementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Runtime resolves managed policies under the caller's business transaction.
// A cache hit still reads the durable revision under the family fence. This
// avoids a Kafka delivery/TTL consistency window on every replica. Only
// compiled global assignments are cached; personal membership is never cached.
type Runtime struct {
	store    repo.ManagedPolicy
	registry *dynamicpolicy.Registry
	clock    clock.Clock
	mu       sync.RWMutex
	cache    map[string]runtimeSnapshot
	history  map[historicalKey]model.ManagedPolicyVersion
}

type runtimeSnapshot struct {
	revision int64
	loadedAt time.Time
	snapshot *dynamicpolicy.Snapshot
}

func NewRuntime(store repo.ManagedPolicy, registry *dynamicpolicy.Registry, clk clock.Clock) (*Runtime, error) {
	if store == nil || registry == nil || clk == nil {
		return nil, fmt.Errorf("managed runtime requires store, registry and clock")
	}
	return &Runtime{store: store, registry: registry, clock: clk, cache: make(map[string]runtimeSnapshot), history: make(map[historicalKey]model.ManagedPolicyVersion)}, nil
}

// Resolve holds a shared family lock until the enclosing transaction commits.
// Future intervals are compiled once and selected by the evaluation clock;
// expiration never depends on a job, cache TTL or an event arriving on time.
// Exclusive Families (first_match / deny_overrides) use this path.
func (r *Runtime) Resolve(ctx context.Context, tx repo.Tx, family string, facts map[string]condition.Value, scopes ...dynamicpolicy.Scope) (dynamicpolicy.Candidate, error) {
	selection, err := r.Select(ctx, tx, family, facts, scopes...)
	if err != nil {
		return dynamicpolicy.Candidate{}, err
	}
	if selection.Denied {
		return selection.Selected[0], cerr.Conflict(dynamicpolicy.ErrDenied)
	}
	if len(selection.Selected) != 1 {
		return dynamicpolicy.Candidate{}, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}
	return selection.Selected[0], nil
}

// Select is the general runtime composition entry point. collect_matches
// callers must use this instead of Resolve. Scope order from the caller only
// identifies applicable partitions; Family.ScopePrecedence ranks them.
func (r *Runtime) Select(ctx context.Context, tx repo.Tx, family string, facts map[string]condition.Value, scopes ...dynamicpolicy.Scope) (dynamicpolicy.Selection, error) {
	q := r.store.Tx(tx)
	if err := q.LockFamily(ctx, family, false); err != nil {
		return dynamicpolicy.Selection{}, err
	}
	now := r.clock.Now()
	revision, err := q.RuntimeRevision(ctx, family)
	if err != nil {
		return dynamicpolicy.Selection{}, err
	}
	r.mu.RLock()
	cached, ok := r.cache[family]
	r.mu.RUnlock()
	if !ok || cached.revision != revision || now.Before(cached.loadedAt) {
		rows, e := q.RuntimeCandidates(ctx, family, "global", "*", now)
		if e != nil {
			return dynamicpolicy.Selection{}, e
		}
		snapshot, e := compileRows(r.registry, rows)
		if e != nil {
			return dynamicpolicy.Selection{}, e
		}
		cached = runtimeSnapshot{revision: revision, loadedAt: now, snapshot: snapshot}
		// Never hold a process mutex while performing database I/O. Concurrent
		// readers may compile once each on a miss; subsequent reads reuse it.
		r.mu.Lock()
		if old, ok := r.cache[family]; !ok || old.revision <= revision {
			r.cache[family] = cached
		}
		r.mu.Unlock()
	}
	applicable := []dynamicpolicy.Scope{{Type: "global", ID: "*"}}
	snapshots := []*dynamicpolicy.Snapshot{cached.snapshot}
	for _, scope := range scopes {
		if scope.ID == "" || scope.Type == "global" {
			continue
		}
		rows, e := q.RuntimeCandidates(ctx, family, scope.Type, scope.ID, now)
		if e != nil {
			return dynamicpolicy.Selection{}, e
		}
		snapshot, e := compileRows(r.registry, rows)
		if e != nil {
			return dynamicpolicy.Selection{}, e
		}
		snapshots = append(snapshots, snapshot)
		applicable = append(applicable, scope)
	}
	familyDef, ok := r.registry.Family(family)
	if !ok {
		return dynamicpolicy.Selection{}, cerr.ServiceUnavailable(fmt.Errorf("unknown policy family %s", family))
	}
	selection, err := dynamicpolicy.Combine(snapshots...).Select(familyDef, applicable, facts, now)
	if err != nil {
		if errors.Is(err, dynamicpolicy.ErrDenied) {
			return selection, err
		}
		return selection, cerr.ServiceUnavailable(err)
	}
	return selection, nil
}

func compileRows(registry *dynamicpolicy.Registry, rows []model.ManagedPolicyCandidate) (*dynamicpolicy.Snapshot, error) {
	if len(rows) > dynamicpolicy.MaxCandidatesPerPartition {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("policy candidate limit exceeded"))
	}
	candidates := make([]dynamicpolicy.Candidate, 0, len(rows))
	for _, row := range rows {
		var expr *condition.Expression
		if err := json.Unmarshal(row.Conditions, &expr); err != nil {
			return nil, err
		}
		candidates = append(candidates, dynamicpolicy.Candidate{AssignmentID: row.ID.String(), PolicyID: row.PolicyID, Version: row.PolicyVersion, Family: row.Family, Scope: row.Scope, SubjectID: row.SubjectID, Priority: row.Priority, ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil, SchemaVersion: row.SchemaVersion, EvaluatorVersion: row.EvaluatorVersion, Configuration: row.Configuration, Conditions: expr})
	}
	return dynamicpolicy.NewSnapshot(registry, candidates)
}

// historicalKey is family-qualified so an identical reference cannot be
// accidentally interpreted by a different evaluator.
type historicalKey struct {
	family string
	ref    policy.Ref
}

func (r *Runtime) Historical(ctx context.Context, scope repo.Queryer, family string, ref policy.Ref) (model.ManagedPolicyVersion, error) {
	key := historicalKey{family, ref}
	r.mu.RLock()
	v, ok := r.history[key]
	r.mu.RUnlock()
	if ok {
		return cloneVersion(v), nil
	}
	id, err := uuid.Parse(ref.ID)
	if err != nil {
		return v, err
	}
	version, err := strconv.Atoi(ref.Version)
	if err != nil || version < 1 {
		return v, fmt.Errorf("invalid historical policy version")
	}
	var q repo.ManagedPolicyReader
	switch s := scope.(type) {
	case repo.Tx:
		q = r.store.Tx(s)
	case repo.Conn:
		q = r.store.Conn(s)
	default:
		return v, fmt.Errorf("historical resolution requires existing connection or transaction")
	}
	v, err = q.GetPublishedVersion(ctx, family, id, version)
	if err != nil {
		return v, err
	}
	f, ok := r.registry.Evaluator(family, v.SchemaVersion, v.EvaluatorVersion)
	if !ok {
		return v, fmt.Errorf("historical evaluator is not registered")
	}
	if err = f.Validate(v.Configuration); err != nil {
		return v, err
	}
	r.mu.Lock()
	// Bound the cache; immutable versions can always be loaded again.
	if len(r.history) >= 512 {
		r.history = make(map[historicalKey]model.ManagedPolicyVersion)
	}
	r.history[key] = cloneVersion(v)
	r.mu.Unlock()
	return cloneVersion(v), nil
}
func cloneVersion(v model.ManagedPolicyVersion) model.ManagedPolicyVersion {
	v.Configuration = append(json.RawMessage(nil), v.Configuration...)
	v.Conditions = append(json.RawMessage(nil), v.Conditions...)
	if v.PublishedAt != nil {
		t := *v.PublishedAt
		v.PublishedAt = &t
	}
	if v.PublishedBy != nil {
		a := *v.PublishedBy
		v.PublishedBy = &a
	}
	return v
}

// FenceMembership must be acquired before taking customer/credit owner locks.
func (r *Runtime) FenceMembership(ctx context.Context, tx repo.Tx) error {
	return r.store.Tx(tx).LockMembershipConfiguration(ctx)
}

// OwnerScopes only uses a locally verified owner and latest group membership.
func (r *Runtime) OwnerScopes(ctx context.Context, tx repo.Tx, owner model.CreditOwnerID) ([]dynamicpolicy.Scope, error) {
	if owner.IsZero() {
		return nil, nil
	}
	scopes := []dynamicpolicy.Scope{{Type: "credit_owner", ID: owner.String()}}
	group, err := r.store.Tx(tx).OwnerGroup(ctx, owner)
	if err != nil {
		return nil, err
	}
	if group != "" {
		scopes = append(scopes, dynamicpolicy.Scope{Type: "credit_group", ID: group})
	}
	return scopes, nil
}
