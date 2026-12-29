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
	// ErrAmbiguousScope signals conflicting subjects for one scope type.
	ErrAmbiguousScope = errors.New("ambiguous policy scope subjects")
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
	classify  ClassifyEffectFn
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
			return nil, fmt.Errorf(
				"%w: %s schema %d evaluator %s",
				ErrEvaluatorUnavailable,
				c.Family,
				c.SchemaVersion,
				c.EvaluatorVersion,
			)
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
		s.index[k] = append(s.index[k], compiledCandidate{c, p, family.ClassifyEffect})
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

// AcceptancePointScope is a BNPL-local policy partition for one point.
const AcceptancePointScope = "merchant_acceptance_point"

// SalesChannelTypeScope partitions commercial defaults by the governed channel kind, never a channel ID.
const SalesChannelTypeScope = "sales_channel_type"

// Selection is the outcome of a Family's declared Composition strategy.
type Selection struct {
	Composition     Composition
	Selected        []Candidate
	Denied          bool
	Denying         *Candidate
	Denials         []Candidate
	EvaluatedAt     time.Time
	ScopePrecedence []string
}

// Select applies the Family's Composition contract across the supplied scopes.
// Scope precedence is Family.ScopePrecedence (code-owned). Caller scope order
// only identifies which partitions participate; it does not rank them.
// Priority is compared only inside one scope/subject. Missing facts and
// evaluator errors fail closed.
func (s *Snapshot) Select(family Family, scopes []Scope, facts map[string]condition.Value, now time.Time) (Selection, error) {
	return s.selectWithTrace(
		family,
		scopes,
		facts,
		now,
		nil,
	)
}

// TraceEntry records the production predicate result before composition.
type TraceEntry struct {
	Candidate Candidate
	Status    string
}

// SelectionTrace keeps candidate applicability and the actual conflict set.
type SelectionTrace struct {
	Entries     []TraceEntry
	Conflicting []Candidate
}

// Trace uses the production selection engine. For first_match it also evaluates
// lower-priority partitions for diagnostics, without changing the selection.
func (s *Snapshot) Trace(family Family, scopes []Scope, facts map[string]condition.Value, now time.Time) (Selection, SelectionTrace, error) {
	var trace SelectionTrace
	selection, err := s.selectWithTrace(
		family,
		scopes,
		facts,
		now,
		&trace,
	)
	return selection, trace, err
}

func (s *Snapshot) selectWithTrace(family Family, scopes []Scope, facts map[string]condition.Value, now time.Time, trace *SelectionTrace) (Selection, error) {
	composition := NormalizeComposition(family.Composition)
	order := family.ScopePrecedence
	if len(order) == 0 {
		order = family.Scopes
	}

	out := Selection{Composition: composition, EvaluatedAt: now, ScopePrecedence: append([]string(nil), order...)}
	if s == nil || now.IsZero() {
		return out, ErrNotConfigured
	}

	applicable, err := indexApplicableScopes(scopes)
	if err != nil {
		return out, err
	}

	switch composition {
	case CompositionCollectMatches:
		matches, err := s.collectOrderedMatches(
			family.Code,
			order,
			applicable,
			facts,
			now,
			trace,
		)
		if err != nil {
			return out, err
		}

		if len(matches) == 0 {
			return out, ErrNotConfigured
		}

		out.Selected = cloneMatches(matches)
		return out, nil

	case CompositionDenyOverrides:
		if family.ClassifyEffect == nil {
			return out, fmt.Errorf("deny_overrides requires ClassifyEffect")
		}

		matches, err := s.collectOrderedMatches(
			family.Code,
			order,
			applicable,
			facts,
			now,
			trace,
		)
		if err != nil {
			return out, err
		}

		if len(matches) == 0 {
			return out, ErrNotConfigured
		}

		// A valid Deny from any scope wins, including lower-precedence scopes.
		for i := range matches {
			entry := matches[i]
			if entry.classify == nil {
				return out, fmt.Errorf("candidate evaluator has no effect classifier")
			}

			effect, e := entry.classify(entry.candidate.Configuration)
			if e != nil {
				return out, e
			}

			if effect == EffectDeny {
				out.Denials = append(out.Denials, cloneCandidate(matches[i].candidate))
				continue
			}

			if effect != EffectAllow {
				return out, fmt.Errorf("unknown policy effect %q", effect)
			}
		}

		if len(out.Denials) > 0 {
			denying := cloneCandidate(out.Denials[0])
			out.Denied = true
			out.Denying = &denying
			out.Selected = []Candidate{cloneCandidate(denying)}
			return out, nil
		}

		selected, e := pickExclusiveByScopePrecedence(matches, order)
		if e != nil {
			if trace != nil && errors.Is(e, ErrConflict) {
				i := 0
				for i < len(matches) && matches[i].candidate.Scope == matches[0].candidate.Scope {
					i++
				}

				trace.Conflicting = topTies(matches[:i])
			}

			return out, e
		}

		out.Selected = []Candidate{selected}
		return out, nil

	default: // CompositionFirstMatch
		var outcome error
		for _, scopeType := range order {
			subjectID, ok := applicable[scopeType]
			if !ok {
				continue
			}

			matches, err := s.matchesInPartition(
				family.Code,
				scopeType,
				subjectID,
				facts,
				now,
				trace,
				len(out.Selected) > 0 || outcome != nil,
			)
			if len(out.Selected) > 0 || outcome != nil {
				if err != nil {
					return out, err
				}

				continue
			}

			if err != nil {
				return out, err
			}

			if len(matches) == 0 {
				continue
			}

			selected, e := pickExclusive(matches)
			if trace == nil {
				if e == nil {
					out.Selected = []Candidate{selected}
				}

				return out, e
			}

			if e != nil {
				outcome = e
				if errors.Is(e, ErrConflict) {
					trace.Conflicting = topTies(matches)
				}
			} else {
				out.Selected = []Candidate{selected}
			}
		}

		if outcome != nil || len(out.Selected) > 0 {
			return out, outcome
		}

		return out, ErrNotConfigured
	}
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

// ValidateUnambiguousScopes rejects two different subjects for the same scope
// before callers read policy rows. Duplicate exact scopes are harmless.
func ValidateUnambiguousScopes(scopes []Scope) error {
	_, err := indexApplicableScopes(scopes)
	return err
}

func indexApplicableScopes(scopes []Scope) (map[string]string, error) {
	out := make(map[string]string, len(scopes))
	for _, scope := range scopes {
		if scope.Type == "" || scope.ID == "" {
			continue
		}

		if prior, exists := out[scope.Type]; exists && prior != scope.ID {
			return nil, fmt.Errorf("%w: %s", ErrAmbiguousScope, scope.Type)
		}

		out[scope.Type] = scope.ID
	}

	return out, nil
}

func topTies(matches []*compiledCandidate) []Candidate {
	end := 1
	for end < len(matches) && matches[end].candidate.Priority == matches[0].candidate.Priority {
		end++
	}

	return cloneMatches(matches[:end])
}

func (s *Snapshot) collectOrderedMatches(
	family string,
	order []string,
	applicable map[string]string,
	facts map[string]condition.Value,
	now time.Time,
	trace *SelectionTrace,
) ([]*compiledCandidate, error) {
	var matches []*compiledCandidate
	for _, scopeType := range order {
		subjectID, ok := applicable[scopeType]
		if !ok {
			continue
		}

		part, err := s.matchesInPartition(
			family,
			scopeType,
			subjectID,
			facts,
			now,
			trace,
			false,
		)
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
	trace *SelectionTrace,
	diagnosticOnly bool,
) ([]*compiledCandidate, error) {
	var matches []*compiledCandidate
	entries := s.index[scopeKey{family, scopeType, subjectID}]
	for i := range entries {
		entry := &entries[i]
		c := entry.candidate
		if now.Before(c.ValidFrom) || c.ValidUntil != nil && !now.Before(*c.ValidUntil) {
			if trace != nil {
				trace.Entries = append(trace.Entries, TraceEntry{cloneCandidate(c), "not_effective"})
			}

			continue
		}

		ok, err := entry.predicate.Match(facts)
		if err != nil {
			if diagnosticOnly && trace != nil {
				trace.Entries = append(trace.Entries, TraceEntry{cloneCandidate(c), "not_evaluated"})
				continue
			}

			return nil, err
		}

		if !ok {
			if trace != nil {
				trace.Entries = append(trace.Entries, TraceEntry{cloneCandidate(c), "not_matched"})
			}

			continue
		}

		if trace != nil {
			trace.Entries = append(trace.Entries, TraceEntry{cloneCandidate(c), "matched"})
		}

		matches = append(matches, entry)
	}

	return matches, nil
}

func pickExclusive(matches []*compiledCandidate) (Candidate, error) {
	if len(matches) == 0 {
		return Candidate{}, ErrNotConfigured
	}

	best := matches[0].candidate
	for i := 1; i < len(matches); i++ {
		if matches[i].candidate.Priority == best.Priority {
			return Candidate{}, ErrConflict
		}

		if matches[i].candidate.Priority < best.Priority {
			break
		}
	}

	return cloneCandidate(best), nil
}

// pickExclusiveByScopePrecedence walks code-owned scope order and picks the
// exclusive highest-priority allow inside the first scope that has allows.
func pickExclusiveByScopePrecedence(matches []*compiledCandidate, order []string) (Candidate, error) {
	byScope := make(map[string][]*compiledCandidate, len(order))
	for _, c := range matches {
		byScope[c.candidate.Scope] = append(byScope[c.candidate.Scope], c)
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

func cloneMatches(in []*compiledCandidate) []Candidate {
	out := make([]Candidate, len(in))
	for i := range in {
		out[i] = cloneCandidate(in[i].candidate)
	}

	return out
}

// Cache publishes complete validated snapshots atomically. It intentionally
// cannot decide whether a cached snapshot is sufficiently fresh to authorize
// a financial mutation; the application must enforce that separately.
type Cache struct{ current atomic.Pointer[Snapshot] }

func (c *Cache) Load() *Snapshot { return c.current.Load() }

// Store publishes a validated snapshot atomically.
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
