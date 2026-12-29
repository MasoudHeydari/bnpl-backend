package policymanagementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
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
	store           repo.ManagedPolicy
	registry        *dynamicpolicy.Registry
	clock           clock.Clock
	mu              sync.RWMutex
	cache           map[string]runtimeSnapshot
	history         map[historicalKey]model.ManagedPolicyVersion
	checkoutHistory checkoutHistory
}

type runtimeSnapshot struct {
	revision int64
	loadedAt time.Time
	snapshot *dynamicpolicy.Snapshot
}

// NewRuntime constructs the managed policy runtime with its immutable checkout stores.
func NewRuntime(
	store repo.ManagedPolicy,
	registry *dynamicpolicy.Registry,
	clk clock.Clock,
	allocations repo.CheckoutDecisionAllocation,
	plans repo.FinancingPlan,
) (*Runtime, error) {
	runtime := &Runtime{
		store:    store,
		registry: registry,
		clock:    clk,
		cache:    make(map[string]runtimeSnapshot),
		history:  make(map[historicalKey]model.ManagedPolicyVersion),
		checkoutHistory: checkoutHistory{
			allocations: allocations,
			plans:       plans,
		},
	}
	if err := runtime.Validate(); err != nil {
		return nil, err
	}

	return runtime, nil
}

// Validate rejects an uninitialized runtime during use-case construction.
func (r *Runtime) Validate() error {
	const op = "policymanagementuc.Runtime.Validate"

	if r == nil {
		return fmt.Errorf("%s: managed policy runtime is required", op)
	}

	if missingRuntimeDependency(r.store) {
		return fmt.Errorf("%s: managed policy repository is required", op)
	}

	if r.registry == nil {
		return fmt.Errorf("%s: evaluator registry is required", op)
	}

	if missingRuntimeDependency(r.clock) {
		return fmt.Errorf("%s: clock is required", op)
	}

	if missingRuntimeDependency(r.checkoutHistory.allocations) {
		return fmt.Errorf("%s: checkout decision allocation repository is required", op)
	}

	if missingRuntimeDependency(r.checkoutHistory.plans) {
		return fmt.Errorf("%s: financing plan repository is required", op)
	}

	return nil
}

// Interface dependencies can hold a typed nil even when the interface is non-nil.
func missingRuntimeDependency(dependency any) bool {
	if dependency == nil {
		return true
	}

	value := reflect.ValueOf(dependency)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()

	default:
		return false
	}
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
	snapshot, err := r.loadSelectionSnapshot(ctx, tx, family, scopes...)
	if err != nil {
		return dynamicpolicy.Selection{}, err
	}

	return snapshot.selectAt(facts, snapshot.loadedAt)
}

// policySelectionSnapshot contains compiled candidates, not an authorization
// result. Its caller holds the durable family fence in the current transaction.
type policySelectionSnapshot struct {
	family     dynamicpolicy.Family
	scopes     []dynamicpolicy.Scope
	candidates *dynamicpolicy.Snapshot
	loadedAt   time.Time
}

func (r *Runtime) loadSelectionSnapshot(ctx context.Context, tx repo.Tx, family string, scopes ...dynamicpolicy.Scope) (policySelectionSnapshot, error) {
	familyDef, ok := r.registry.Family(family)
	if !ok {
		return policySelectionSnapshot{}, cerr.ServiceUnavailable(fmt.Errorf("unknown policy family %s", family))
	}

	applicable := []dynamicpolicy.Scope{{Type: "global", ID: "*"}}
	applicable = append(applicable, scopes...)
	if err := dynamicpolicy.ValidateUnambiguousScopes(applicable); err != nil {
		return policySelectionSnapshot{}, cerr.InvalidArgument(err)
	}

	q := r.store.Tx(tx)
	if err := q.LockFamily(ctx, family, false); err != nil {
		return policySelectionSnapshot{}, err
	}

	now := r.clock.Now()
	revision, err := q.RuntimeRevision(ctx, family)
	if err != nil {
		return policySelectionSnapshot{}, err
	}

	r.mu.RLock()
	cached, ok := r.cache[family]
	r.mu.RUnlock()
	if !ok || cached.revision != revision || now.Before(cached.loadedAt) {
		rows, e := q.RuntimeCandidates(ctx, family, "global", "*", now)
		if e != nil {
			return policySelectionSnapshot{}, e
		}

		snapshot, e := compileRows(r.registry, rows)
		if e != nil {
			return policySelectionSnapshot{}, e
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

	seen := map[dynamicpolicy.Scope]bool{{Type: "global", ID: "*"}: true}
	snapshots := []*dynamicpolicy.Snapshot{cached.snapshot}
	for _, scope := range scopes {
		if scope.ID == "" || scope.Type == "global" || seen[scope] || !slices.Contains(familyDef.Scopes, scope.Type) {
			continue
		}

		seen[scope] = true
		rows, e := q.RuntimeCandidates(ctx, family, scope.Type, scope.ID, now)
		if e != nil {
			return policySelectionSnapshot{}, e
		}

		snapshot, e := compileRows(r.registry, rows)
		if e != nil {
			return policySelectionSnapshot{}, e
		}

		snapshots = append(snapshots, snapshot)
	}

	return policySelectionSnapshot{family: familyDef, scopes: applicable, candidates: dynamicpolicy.Combine(snapshots...), loadedAt: now}, nil
}

func (s policySelectionSnapshot) selectAt(facts map[string]condition.Value, at time.Time) (dynamicpolicy.Selection, error) {
	selection, err := s.candidates.Select(s.family, s.scopes, facts, at)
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

	candidates, err := appendPolicyCandidates(nil, rows)
	if err != nil {
		return nil, err
	}

	return dynamicpolicy.NewSnapshot(registry, candidates)
}

func appendPolicyCandidates(candidates []dynamicpolicy.Candidate, rows []model.ManagedPolicyCandidate) ([]dynamicpolicy.Candidate, error) {
	candidates = slices.Grow(candidates, len(rows))
	for _, row := range rows {
		var expr *condition.Expression
		if err := json.Unmarshal(row.Conditions, &expr); err != nil {
			return nil, cerr.ServiceUnavailable(err)
		}

		candidates = append(candidates, dynamicpolicy.Candidate{AssignmentID: row.ID.String(), PolicyID: row.PolicyID, Version: row.PolicyVersion,
			Family: row.Family, Scope: row.Scope, SubjectID: row.SubjectID, Priority: row.Priority, ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil,
			SchemaVersion: row.SchemaVersion, EvaluatorVersion: row.EvaluatorVersion, Configuration: row.Configuration, Conditions: expr})
	}

	return candidates, nil
}

// historicalKey is family-qualified so an identical reference cannot be
// accidentally interpreted by a different evaluator.
type historicalKey struct {
	family string
	ref    policy.Ref
}

// Historical loads the exact immutable published policy generation.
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
		return v, cerr.ServiceUnavailable(fmt.Errorf(
			"%w: family=%s schema=%d evaluator=%s",
			dynamicpolicy.ErrEvaluatorUnavailable,
			family,
			v.SchemaVersion,
			v.EvaluatorVersion,
		))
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
	storeQ := r.store.Tx(tx)
	return storeQ.LockMembershipConfiguration(ctx)
}

// OwnerScopes only uses a locally verified owner and latest group membership.
func (r *Runtime) OwnerScopes(ctx context.Context, tx repo.Tx, owner model.CreditOwnerID) ([]dynamicpolicy.Scope, error) {
	if owner.IsZero() {
		return nil, nil
	}

	scopes := []dynamicpolicy.Scope{{Type: "credit_owner", ID: owner.String()}}
	storeQ := r.store.Tx(tx)
	group, err := storeQ.OwnerGroup(ctx, owner)
	if err != nil {
		return nil, err
	}

	if group != "" {
		scopes = append(scopes, dynamicpolicy.Scope{Type: "credit_group", ID: group})
	}

	return scopes, nil
}
