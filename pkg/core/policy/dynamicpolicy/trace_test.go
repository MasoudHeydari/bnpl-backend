package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

func TestTraceAgreesWithProductionAndClassifiesCandidates(t *testing.T) {
	t.Parallel()
	for _, composition := range []Composition{CompositionFirstMatch, CompositionCollectMatches, CompositionDenyOverrides} {
		t.Run(string(composition), func(t *testing.T) {
			f := Family{Code: "trace", SchemaVersion: 1, EvaluatorVersion: "v1", Schema: json.RawMessage(`{}`), Scopes: []string{"global", "credit_owner"}, ScopePrecedence: []string{"credit_owner", "global"}, Composition: composition,
				Fields: map[string]condition.Kind{"eligible": condition.Boolean}, Validate: func(json.RawMessage) error { return nil },
				ClassifyEffect: func(raw json.RawMessage) (Effect, error) {
					if string(raw) == `{"deny":true}` {
						return EffectDeny, nil
					}

					return EffectAllow, nil
				}}
			r, err := NewRegistry(f)
			if err != nil {
				t.Fatal(err)
			}

			f, _ = r.Family(f.Code)
			at := time.Date(
				2026,
				1,
				1,
				0,
				0,
				0,
				0,
				time.UTC,
			)
			owner := Candidate{AssignmentID: "owner", PolicyID: "p", Version: "1", Family: f.Code, Scope: "credit_owner", SubjectID: "owner", Priority: 1, ValidFrom: at, SchemaVersion: 1, EvaluatorVersion: "v1", Configuration: json.RawMessage(`{}`)}
			lower := owner
			lower.AssignmentID = "lower"
			lower.Scope = "global"
			lower.SubjectID = "*"
			lower.Priority = 99
			lower.Configuration = json.RawMessage(`{"deny":true}`)
			future := lower
			future.AssignmentID = "future"
			future.ValidFrom = at.Add(time.Hour)
			excluded := lower
			excluded.AssignmentID = "excluded"
			excluded.Priority = 98
			if err := json.Unmarshal([]byte(`{"field":"eligible","operator":"eq","value":true}`), &excluded.Conditions); err != nil {
				t.Fatal(err)
			}

			snapshot, err := NewSnapshot(r, []Candidate{owner, lower, future, excluded})
			if err != nil {
				t.Fatal(err)
			}

			fact, err := condition.DecodeFact(condition.Boolean, json.RawMessage(`false`))
			if err != nil {
				t.Fatal(err)
			}

			facts := map[string]condition.Value{"eligible": fact}
			scopes := []Scope{{Type: "global", ID: "*"}, {Type: "credit_owner", ID: "owner"}}
			live, err := snapshot.Select(f, scopes, facts, at)
			if err != nil {
				t.Fatal(err)
			}

			selected, trace, err := snapshot.Trace(f, scopes, facts, at)
			if err != nil || !reflect.DeepEqual(live, selected) {
				t.Fatalf("production=%+v simulation=%+v err=%v", live, selected, err)
			}

			states := map[string]string{}
			for _, entry := range trace.Entries {
				states[entry.Candidate.AssignmentID] = entry.Status
			}

			if states["future"] != "not_effective" || states["excluded"] != "not_matched" || states["owner"] != "matched" || states["lower"] != "matched" {
				t.Fatalf("wrong states: %v", states)
			}

			switch composition {
			case CompositionFirstMatch:
				if len(selected.Selected) != 1 || selected.Selected[0].AssignmentID != "owner" {
					t.Fatal(selected)
				}

			case CompositionCollectMatches:
				if len(selected.Selected) != 2 || selected.Selected[0].AssignmentID != "owner" {
					t.Fatal(selected)
				}

			case CompositionDenyOverrides:
				if !selected.Denied || len(selected.Denials) != 1 || selected.Denying.AssignmentID != "lower" {
					t.Fatal(selected)
				}
			}

			for _, ambiguous := range [][]Scope{{{Type: "credit_owner", ID: "owner"}, {Type: "credit_owner", ID: "other"}}, {{Type: "credit_owner", ID: "other"}, {Type: "credit_owner", ID: "owner"}}} {
				if _, err := snapshot.Select(f, ambiguous, facts, at); !errors.Is(err, ErrAmbiguousScope) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestTraceConflictIdentifiesOnlyWinningPriorityTie(t *testing.T) {
	f := Family{Code: "trace", SchemaVersion: 1, EvaluatorVersion: "v1", Schema: json.RawMessage(`{}`), Validate: func(json.RawMessage) error { return nil }}
	r, err := NewRegistry(f)
	if err != nil {
		t.Fatal(err)
	}

	f, _ = r.Family(f.Code)
	now := time.Date(
		2026,
		1,
		1,
		0,
		0,
		0,
		0,
		time.UTC,
	)
	c := Candidate{AssignmentID: "a", PolicyID: "p", Version: "1", Family: f.Code, Scope: "global", SubjectID: "*", Priority: 20, ValidFrom: now, SchemaVersion: 1, EvaluatorVersion: "v1", Configuration: json.RawMessage(`{}`)}
	b := c
	b.AssignmentID = "b"
	low := c
	low.AssignmentID = "lower"
	low.Priority = 10
	snap, err := NewSnapshot(r, []Candidate{low, c, b})
	if err != nil {
		t.Fatal(err)
	}

	_, trace, err := snap.Trace(f, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if !errors.Is(err, ErrConflict) || len(trace.Conflicting) != 2 || trace.Conflicting[0].AssignmentID != "a" || trace.Conflicting[1].AssignmentID != "b" {
		t.Fatalf("trace=%+v err=%v", trace, err)
	}
}
