package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

func TestSelect_FirstMatchUsesScopePrecedenceNotPriorityAcrossScopes(t *testing.T) {
	t.Parallel()

	r, err := NewRegistry(Family{
		Code:             "test",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Scopes:           []string{"global", "credit_owner", "credit_group"},
		ScopePrecedence:  []string{"credit_owner", "credit_group", "global"},
		Composition:      CompositionFirstMatch,
		Validate:         func(json.RawMessage) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	owner := Candidate{
		AssignmentID: "owner", PolicyID: "p", Version: "1", Family: "test",
		Scope: "credit_owner", SubjectID: "o1", Priority: 1, ValidFrom: now,
		SchemaVersion: 1, EvaluatorVersion: "v1", Configuration: json.RawMessage(`{}`),
	}
	group := owner
	group.AssignmentID = "group"
	group.Scope = "credit_group"
	group.SubjectID = "g1"
	group.Priority = 100
	global := owner
	global.AssignmentID = "global"
	global.Scope = "global"
	global.SubjectID = "*"
	global.Priority = 50

	s, err := NewSnapshot(r, []Candidate{owner, group, global})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")

	// Caller supplies scopes in reverse order; result must still prefer owner.
	got, err := s.ResolveFamily(family, []Scope{
		{Type: "global", ID: "*"},
		{Type: "credit_group", ID: "g1"},
		{Type: "credit_owner", ID: "o1"},
	}, nil, now)
	if err != nil || got.AssignmentID != "owner" {
		t.Fatalf("expected owner by scope precedence, got %+v err=%v", got, err)
	}
}

func TestSelect_FirstMatchConflictOnlyWithinSameScope(t *testing.T) {
	t.Parallel()

	r, err := NewRegistry(Family{
		Code:             "test",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Scopes:           []string{"global", "credit_owner"},
		ScopePrecedence:  []string{"credit_owner", "global"},
		Composition:      CompositionFirstMatch,
		Validate:         func(json.RawMessage) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := Candidate{
		AssignmentID: "a1", PolicyID: "p", Version: "1", Family: "test",
		Scope: "credit_owner", SubjectID: "o1", Priority: 10, ValidFrom: now,
		SchemaVersion: 1, EvaluatorVersion: "v1", Configuration: json.RawMessage(`{}`),
	}
	b := a
	b.AssignmentID = "a2"
	s, err := NewSnapshot(r, []Candidate{a, b})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")
	if _, err := s.ResolveFamily(family, []Scope{{Type: "credit_owner", ID: "o1"}}, nil, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected in-scope conflict, got %v", err)
	}
}

func TestSelect_DenyOverridesHonorsLowerScopeDeny(t *testing.T) {
	t.Parallel()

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

	r, err := NewRegistry(Family{
		Code:             "test",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Scopes:           []string{"global", "credit_owner"},
		ScopePrecedence:  []string{"credit_owner", "global"},
		Composition:      CompositionDenyOverrides,
		ClassifyEffect:   classify,
		Validate:         func(json.RawMessage) error { return nil },
		Fields:           map[string]condition.Kind{},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	allow := Candidate{
		AssignmentID: "allow", PolicyID: "p", Version: "1", Family: "test",
		Scope: "credit_owner", SubjectID: "o1", Priority: 10, ValidFrom: now,
		SchemaVersion: 1, EvaluatorVersion: "v1",
		Configuration: json.RawMessage(`{"effect":"allow"}`),
	}
	deny := allow
	deny.AssignmentID = "deny"
	deny.Scope = "global"
	deny.SubjectID = "*"
	deny.Priority = 1
	deny.Configuration = json.RawMessage(`{"effect":"deny"}`)

	s, err := NewSnapshot(r, []Candidate{allow, deny})
	if err != nil {
		t.Fatal(err)
	}
	family, _ := r.Family("test")
	selection, err := s.Select(family, []Scope{
		{Type: "credit_owner", ID: "o1"},
		{Type: "global", ID: "*"},
	}, nil, now)
	if err != nil || !selection.Denied || selection.Denying == nil || selection.Denying.AssignmentID != "deny" {
		t.Fatalf("lower-scope deny must win, got %+v err=%v", selection, err)
	}
}

func TestRegistryRejectsIncompleteScopePrecedence(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(Family{
		Code:             "bad",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Scopes:           []string{"global", "credit_owner"},
		ScopePrecedence:  []string{"credit_owner"},
		Validate:         func(json.RawMessage) error { return nil },
	})
	if err == nil {
		t.Fatal("expected incomplete precedence to fail")
	}
}
