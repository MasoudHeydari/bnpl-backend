package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

var (
	// ErrNotConfigured means there is no effective matching business policy.
	ErrNotConfigured = errors.New("policy not configured")
	// ErrConflict means multiple matching policies have the same precedence
	// inside one scope/subject partition.
	ErrConflict = errors.New("ambiguous policy precedence")
	// ErrDenied means deny_overrides selected an explicit Deny effect.
	ErrDenied = errors.New("policy denied")
)

// Candidate is an immutable published version and one assignment interval.
// The caller obtains scope identities from trusted domain facts, never HTTP input.
type Candidate struct {
	AssignmentID     string
	PolicyID         string
	Version          string
	Family           string
	Scope            string
	SubjectID        string
	Priority         int
	ValidFrom        time.Time
	ValidUntil       *time.Time
	SchemaVersion    int
	EvaluatorVersion string
	Configuration    json.RawMessage
	Conditions       *condition.Expression
}

type compiledCandidate struct {
	candidate Candidate
	predicate condition.Predicate
}
type scopeKey struct{ family, scope, subject string }

// Snapshot indexes assignments by family and scope. No SQL, JSON parsing, or
// global scan is necessary for a normal request. The snapshot is advisory;
// authoritative writes must fence the configuration used within their transaction.
type Snapshot struct {
	index map[scopeKey][]compiledCandidate
}

func NewSnapshot(registry *Registry, candidates []Candidate) (*Snapshot, error) {
	if registry == nil {
		return nil, fmt.Errorf("policy registry required")
	}
	s := &Snapshot{index: map[scopeKey][]compiledCandidate{}}
	ids := map[string]bool{}
	for _, c := range candidates {
		if c.AssignmentID == "" || ids[c.AssignmentID] || c.PolicyID == "" || c.Version == "" || c.Scope == "" || c.SubjectID == "" || c.ValidFrom.IsZero() || c.ValidUntil != nil && !c.ValidUntil.After(c.ValidFrom) {
			return nil, fmt.Errorf("invalid assignment %q", c.AssignmentID)
		}
		ids[c.AssignmentID] = true
		family, ok := registry.Evaluator(c.Family, c.SchemaVersion, c.EvaluatorVersion)
		if !ok {
			return nil, fmt.Errorf("unsupported family/schema/evaluator %s", c.Family)
		}
		if err := family.Validate(c.Configuration); err != nil {
			return nil, fmt.Errorf("invalid configuration %s: %w", c.PolicyID, err)
		}
		p, err := CompileConditions(family, c.Configuration, c.Conditions)
		if err != nil {
			return nil, err
		}
		c.Configuration = append(json.RawMessage(nil), c.Configuration...)
		c.Conditions = nil
		if c.ValidUntil != nil {
			t := *c.ValidUntil
			c.ValidUntil = &t
		}
		k := scopeKey{c.Family, c.Scope, c.SubjectID}
		s.index[k] = append(s.index[k], compiledCandidate{c, p})
	}
	for k, items := range s.index {
		sort.Slice(items, func(i, j int) bool {
			if items[i].candidate.Priority != items[j].candidate.Priority {
				return items[i].candidate.Priority > items[j].candidate.Priority
			}
			return items[i].candidate.AssignmentID < items[j].candidate.AssignmentID
		})
		s.index[k] = items
	}
	return s, nil
}

// Scope identifies one applicable assignment scope. Global is represented by
// {Type:"global", ID:"*"}; no implicit fallback is invented by the resolver.
type Scope struct{ Type, ID string }

// Selection is the outcome of a Family's declared Composition strategy.
type Selection struct {
	Composition Composition
	Selected    []Candidate
	Denied      bool
	Denying     *Candidate
}

// Select applies the Family's Composition contract across the supplied scopes.
// Scope precedence is Family.ScopePrecedence (code-owned). Caller scope order
// only identifies which partitions participate; it does not rank them.
// Priority is compared only inside one scope/subject. Missing facts and
// evaluator errors fail closed.
func (s *Snapshot) Select(family Family, scopes []Scope, facts map[string]condition.Value, now time.Time) (Selection, error) {
	composition := NormalizeComposition(family.Composition)
	out := Selection{Composition: composition}
	if s == nil || now.IsZero() {
		return out, ErrNotConfigured
	}

	applicable := indexApplicableScopes(scopes)
	order := family.ScopePrecedence
	if len(order) == 0 {
		order = family.Scopes
	}

	switch composition {
	case CompositionCollectMatches:
		matches, err := s.collectOrderedMatches(family.Code, order, applicable, facts, now)
		if err != nil {
			return out, err
		}
		if len(matches) == 0 {
			return out, ErrNotConfigured
		}
		out.Selected = cloneCandidates(matches)
		return out, nil

	case CompositionDenyOverrides:
		if family.ClassifyEffect == nil {
			return out, fmt.Errorf("deny_overrides requires ClassifyEffect")
		}
		matches, err := s.collectOrderedMatches(family.Code, order, applicable, facts, now)
		if err != nil {
			return out, err
		}
		if len(matches) == 0 {
			return out, ErrNotConfigured
		}
		// A valid Deny from any scope wins, including lower-precedence scopes.
		for i := range matches {
			effect, e := family.ClassifyEffect(matches[i].Configuration)
			if e != nil {
				return out, e
			}
			if effect == EffectDeny {
				denying := cloneCandidate(matches[i])
				out.Denied = true
				out.Denying = &denying
				out.Selected = []Candidate{denying}
				return out, nil
			}
			if effect != EffectAllow {
				return out, fmt.Errorf("unknown policy effect %q", effect)
			}
		}
		selected, e := pickExclusiveByScopePrecedence(matches, order)
		if e != nil {
			return out, e
		}
		out.Selected = []Candidate{selected}
		return out, nil

	default: // CompositionFirstMatch
		for _, scopeType := range order {
			subjectID, ok := applicable[scopeType]
			if !ok {
				continue
			}
			matches, err := s.matchesInPartition(family.Code, scopeType, subjectID, facts, now)
			if err != nil {
				return out, err
			}
			if len(matches) == 0 {
				continue
			}
			selected, e := pickExclusive(matches)
			if e != nil {
				return out, e
			}
			out.Selected = []Candidate{selected}
			return out, nil
		}
		return out, ErrNotConfigured
	}
}

// Resolve selects exactly one policy using first_match semantics. Families that
// declare collect_matches or deny_overrides must call Select instead.
func (s *Snapshot) Resolve(family string, scopes []Scope, facts map[string]condition.Value, now time.Time) (Candidate, error) {
	selection, err := s.Select(Family{
		Code:            family,
		Composition:     CompositionFirstMatch,
		Scopes:          []string{"global"},
		ScopePrecedence: []string{"global"},
	}, scopes, facts, now)
	if err != nil {
		return Candidate{}, err
	}
	if len(selection.Selected) != 1 {
		return Candidate{}, ErrNotConfigured
	}
	return selection.Selected[0], nil
}

// ResolveFamily applies the registered Family composition and returns the
// exclusive selected candidate. collect_matches must use Select directly.
func (s *Snapshot) ResolveFamily(family Family, scopes []Scope, facts map[string]condition.Value, now time.Time) (Candidate, error) {
	composition := NormalizeComposition(family.Composition)
	if composition == CompositionCollectMatches {
		return Candidate{}, fmt.Errorf("family %s uses collect_matches; call Select", family.Code)
	}
	selection, err := s.Select(family, scopes, facts, now)
	if err != nil {
		return Candidate{}, err
	}
	if selection.Denied {
		return selection.Selected[0], ErrDenied
	}
	if len(selection.Selected) != 1 {
		return Candidate{}, ErrNotConfigured
	}
	return selection.Selected[0], nil
}

func indexApplicableScopes(scopes []Scope) map[string]string {
	out := make(map[string]string, len(scopes))
	for _, scope := range scopes {
		if scope.Type == "" || scope.ID == "" {
			continue
		}
		if _, exists := out[scope.Type]; exists {
			continue
		}
		out[scope.Type] = scope.ID
	}
	return out
}

func (s *Snapshot) collectOrderedMatches(
	family string,
	order []string,
	applicable map[string]string,
	facts map[string]condition.Value,
	now time.Time,
) ([]Candidate, error) {
	var matches []Candidate
	for _, scopeType := range order {
		subjectID, ok := applicable[scopeType]
		if !ok {
			continue
		}
		part, err := s.matchesInPartition(family, scopeType, subjectID, facts, now)
		if err != nil {
			return nil, err
		}
		matches = append(matches, part...)
	}
	return matches, nil
}

func (s *Snapshot) matchesInPartition(
	family, scopeType, subjectID string,
	facts map[string]condition.Value,
	now time.Time,
) ([]Candidate, error) {
	var matches []Candidate
	for _, entry := range s.index[scopeKey{family, scopeType, subjectID}] {
		c := entry.candidate
		if now.Before(c.ValidFrom) || c.ValidUntil != nil && !now.Before(*c.ValidUntil) {
			continue
		}
		ok, err := entry.predicate.Match(facts)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		matches = append(matches, c)
	}
	return matches, nil
}

func pickExclusive(matches []Candidate) (Candidate, error) {
	if len(matches) == 0 {
		return Candidate{}, ErrNotConfigured
	}
	best := matches[0]
	for i := 1; i < len(matches); i++ {
		if matches[i].Priority == best.Priority {
			return Candidate{}, ErrConflict
		}
		if matches[i].Priority < best.Priority {
			break
		}
	}
	return cloneCandidate(best), nil
}

// pickExclusiveByScopePrecedence walks code-owned scope order and picks the
// exclusive highest-priority allow inside the first scope that has allows.
func pickExclusiveByScopePrecedence(matches []Candidate, order []string) (Candidate, error) {
	byScope := make(map[string][]Candidate, len(order))
	for _, c := range matches {
		byScope[c.Scope] = append(byScope[c.Scope], c)
	}
	for _, scopeType := range order {
		part := byScope[scopeType]
		if len(part) == 0 {
			continue
		}
		return pickExclusive(part)
	}
	return Candidate{}, ErrNotConfigured
}

func cloneCandidate(c Candidate) Candidate {
	c.Configuration = append(json.RawMessage(nil), c.Configuration...)
	if c.ValidUntil != nil {
		t := *c.ValidUntil
		c.ValidUntil = &t
	}
	return c
}

func cloneCandidates(in []Candidate) []Candidate {
	out := make([]Candidate, len(in))
	for i := range in {
		out[i] = cloneCandidate(in[i])
	}
	return out
}

// Cache publishes complete validated snapshots atomically. It intentionally
// cannot decide whether a cached snapshot is sufficiently fresh to authorize
// a financial mutation; the application must enforce that separately.
type Cache struct{ current atomic.Pointer[Snapshot] }

func (c *Cache) Load() *Snapshot { return c.current.Load() }
func (c *Cache) Store(s *Snapshot) error {
	if s == nil {
		return fmt.Errorf("nil policy snapshot")
	}
	c.current.Store(s)
	return nil
}

// Combine creates a request-local index over already compiled snapshots. It
// shares immutable candidate slices, not mutable policy configuration.
func Combine(snapshots ...*Snapshot) *Snapshot {
	s := &Snapshot{index: map[scopeKey][]compiledCandidate{}}
	for _, snapshot := range snapshots {
		if snapshot == nil {
			continue
		}
		for k, entries := range snapshot.index {
			s.index[k] = entries
		}
	}
	return s
}

// CompileConditions adds code-owned applicability constraints to an admin's
// condition. An admin cannot remove them or change the evaluator's invariants.
func CompileConditions(f Family, raw json.RawMessage, expr *condition.Expression) (condition.Predicate, error) {
	if f.ImplicitConditions != nil {
		implicit, err := f.ImplicitConditions(raw)
		if err != nil {
			return condition.Predicate{}, err
		}
		if implicit != nil {
			if expr == nil {
				expr = implicit
			} else {
				expr = &condition.Expression{All: []condition.Expression{*implicit, *expr}}
			}
		}
	}
	return condition.Compile(expr, f.Fields)
}
