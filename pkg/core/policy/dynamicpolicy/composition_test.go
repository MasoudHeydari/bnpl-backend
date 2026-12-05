package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

func compositionFixture(t *testing.T, composition Composition, classify ClassifyEffectFn) (*Registry, Candidate, time.Time) {
	t.Helper()
	r, err := NewRegistry(Family{
		Code:             "test",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Composition:      composition,
		Fields:           map[string]condition.Kind{"amount": condition.Integer},
		Validate: func(raw json.RawMessage) error {
			var cfg map[string]json.RawMessage
			return json.Unmarshal(raw, &cfg)
		},
		ClassifyEffect: classify,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return r, Candidate{
		AssignmentID:     "a",
		PolicyID:         "p",
		Version:          "1",
		Family:           "test",
		Scope:            "global",
		SubjectID:        "*",
		Priority:         1,
		ValidFrom:        now,
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Configuration:    json.RawMessage(`{"limit":10,"effect":"allow"}`),
	}, now
}

func TestRegistryRejectsDenyOverridesWithoutClassifier(t *testing.T) {
	_, err := NewRegistry(Family{
		Code:             "bad",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Composition:      CompositionDenyOverrides,
		Validate:         func(json.RawMessage) error { return nil },
	})
	if err == nil {
		t.Fatal("expected deny_overrides without ClassifyEffect to fail")
	}
}

func TestRegistryRejectsUnknownComposition(t *testing.T) {
	_, err := NewRegistry(Family{
		Code:             "bad",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Composition:      Composition("random"),
		Validate:         func(json.RawMessage) error { return nil },
	})
	if err == nil {
		t.Fatal("expected unknown composition to fail")
	}
}

func TestSelectCollectMatches(t *testing.T) {
	r, a, now := compositionFixture(t, CompositionCollectMatches, nil)
	b := a
	b.AssignmentID = "b"
	b.Priority = 2
	b.Version = "2"
	c := a
	c.AssignmentID = "c"
	c.Priority = 2
	c.Version = "3"
	s, err := NewSnapshot(r, []Candidate{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")
	selection, err := s.Select(family, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Composition != CompositionCollectMatches || len(selection.Selected) != 3 {
		t.Fatalf("got %+v", selection)
	}
	if selection.Selected[0].AssignmentID != "b" || selection.Selected[1].AssignmentID != "c" {
		t.Fatalf("expected stable priority then identity order, got %+v", selection.Selected)
	}
}

func TestSelectDenyOverrides(t *testing.T) {
	classify := func(raw json.RawMessage) (Effect, error) {
		var cfg struct {
			Effect string `json:"effect"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return "", err
		}
		switch cfg.Effect {
		case "deny":
			return EffectDeny, nil
		case "allow":
			return EffectAllow, nil
		default:
			return "", errors.New("missing effect")
		}
	}
	r, allow, now := compositionFixture(t, CompositionDenyOverrides, classify)
	allow.Priority = 10
	deny := allow
	deny.AssignmentID = "deny"
	deny.Priority = 5
	deny.Configuration = json.RawMessage(`{"limit":1,"effect":"deny"}`)
	lowAllow := allow
	lowAllow.AssignmentID = "low"
	lowAllow.Priority = 1
	s, err := NewSnapshot(r, []Candidate{allow, deny, lowAllow})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")
	selection, err := s.Select(family, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil || !selection.Denied || selection.Denying == nil || selection.Denying.AssignmentID != "deny" {
		t.Fatalf("expected deny to win, got %+v err=%v", selection, err)
	}
	if _, err = s.ResolveFamily(family, []Scope{{Type: "global", ID: "*"}}, nil, now); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected ErrDenied, got %v", err)
	}

	s, err = NewSnapshot(r, []Candidate{allow, lowAllow})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ResolveFamily(family, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil || got.AssignmentID != "a" {
		t.Fatalf("expected highest allow, got %+v err=%v", got, err)
	}
}

func TestResolveFamilyRejectsCollectMatchesShortcut(t *testing.T) {
	r, a, now := compositionFixture(t, CompositionCollectMatches, nil)
	s, err := NewSnapshot(r, []Candidate{a})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")
	if _, err = s.ResolveFamily(family, []Scope{{Type: "global", ID: "*"}}, nil, now); err == nil {
		t.Fatal("collect_matches must not use ResolveFamily")
	}
}

func TestCurrentFamiliesDefaultToFirstMatch(t *testing.T) {
	r, a, now := compositionFixture(t, "", nil)
	family, ok := r.Family("test")
	if !ok || family.Composition != CompositionFirstMatch {
		t.Fatalf("empty composition must normalize to first_match: %+v", family)
	}
	s, err := NewSnapshot(r, []Candidate{a})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ResolveFamily(family, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil || got.AssignmentID != "a" {
		t.Fatalf("got %+v err=%v", got, err)
	}
}
