package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

func fixture(t *testing.T) (*Registry, Candidate, time.Time) {
	t.Helper()
	r, err := NewRegistry(Family{Code: "test", SchemaVersion: 1, EvaluatorVersion: "v1", Schema: json.RawMessage(`{"type":"object"}`), Fields: map[string]condition.Kind{"amount": condition.Integer}, Validate: func(raw json.RawMessage) error { var n map[string]int; return json.Unmarshal(raw, &n) }})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return r, Candidate{AssignmentID: "a", PolicyID: "p", Version: "1", Family: "test", Scope: "global", SubjectID: "*", Priority: 1, ValidFrom: now, SchemaVersion: 1, EvaluatorVersion: "v1", Configuration: json.RawMessage(`{"limit":10}`)}, now
}
func TestResolvePriorityAndHalfOpenInterval(t *testing.T) {
	r, a, now := fixture(t)
	family, _ := r.Family("test")
	b := a
	b.AssignmentID = "b"
	b.Version = "2"
	b.Priority = 2
	end := now.Add(time.Hour)
	b.ValidUntil = &end
	b.Conditions = &condition.Expression{Field: "amount", Operator: "gte", Value: json.RawMessage(`10`)}
	s, e := NewSnapshot(r, []Candidate{a, b})
	if e != nil {
		t.Fatal(e)
	}

	scopes := []Scope{{Type: "global", ID: "*"}}
	facts := map[string]condition.Value{"amount": condition.IntegerValue(10)}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{{now, "2"}, {end, "1"}} {
		got, e := s.ResolveFamily(family, scopes, facts, tc.at)
		if e != nil || got.Version != tc.want {
			t.Fatalf("got %+v, %v; want %s", got, e, tc.want)
		}
	}

	if _, e = s.ResolveFamily(family, scopes, nil, now); e == nil {
		t.Fatal("missing fact allowed")
	}
}
func TestResolveConflictAndImmutability(t *testing.T) {
	r, a, now := fixture(t)
	family, _ := r.Family("test")
	b := a
	b.AssignmentID = "b"
	scopes := []Scope{{Type: "global", ID: "*"}}
	s, e := NewSnapshot(r, []Candidate{a, b})
	if e != nil {
		t.Fatal(e)
	}

	if _, e = s.ResolveFamily(family, scopes, nil, now); !errors.Is(e, ErrConflict) {
		t.Fatalf("expected conflict: %v", e)
	}

	s, e = NewSnapshot(r, []Candidate{a})
	if e != nil {
		t.Fatal(e)
	}

	a.Configuration[0] = '!'
	got, e := s.ResolveFamily(family, scopes, nil, now)
	if e != nil || !json.Valid(got.Configuration) {
		t.Fatal("input alias corrupted snapshot")
	}

	got.Configuration[0] = '!'
	got, e = s.ResolveFamily(family, scopes, nil, now)
	if e != nil || !json.Valid(got.Configuration) {
		t.Fatal("output alias corrupted snapshot")
	}

	if _, e = s.ResolveFamily(Family{Code: "missing", Scopes: []string{"global"}}, scopes, nil, now); !errors.Is(e, ErrNotConfigured) {
		t.Fatal(e)
	}
}

// A combined request snapshot must not mutate the cached global index.
func TestCombineDoesNotMutateSource(t *testing.T) {
	global := &Snapshot{index: map[scopeKey][]compiledCandidate{{family: "f", scope: "global", subject: "*"}: {}}}
	local := &Snapshot{index: map[scopeKey][]compiledCandidate{{family: "f", scope: "credit_owner", subject: "one"}: {}}}
	merged := Combine(global, local)
	if len(merged.index) != 2 || len(global.index) != 1 || len(local.index) != 1 {
		t.Fatal("snapshot combination changed source")
	}
}
