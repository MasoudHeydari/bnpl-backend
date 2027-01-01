package dynamicpolicy

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
)

func TestRegistry_HistoricalEvaluatorKeepsV1WhileCurrentIsV2(t *testing.T) {
	t.Parallel()

	v1 := Family{
		Code:             "demo",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Scopes:           []string{"global"},
		Composition:      CompositionFirstMatch,
		Factory: ConfiguredFactory(func(policy.Ref, json.RawMessage) (string, error) {
			return "old algorithm", nil
		}),
		Validate: func(raw json.RawMessage) error {
			var cfg map[string]int
			return json.Unmarshal(raw, &cfg)
		},
	}
	v2 := v1
	v2.EvaluatorVersion = "v2"
	v2.Validate = func(raw json.RawMessage) error {
		var cfg map[string]string
		return json.Unmarshal(raw, &cfg)
	}

	r, err := NewRegistryWithHistorical([]Family{v2}, []Family{v1})
	if err != nil {
		t.Fatal(err)
	}

	current, ok := r.Family("demo")
	if !ok || current.EvaluatorVersion != "v2" {
		t.Fatalf("current must be v2, got %+v", current)
	}

	hist, ok := r.Evaluator("demo", 1, "v1")
	if !ok || hist.EvaluatorVersion != "v1" {
		t.Fatalf("historical v1 must resolve, got %+v ok=%v", hist, ok)
	}

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	legacy := Candidate{
		AssignmentID: "legacy", PolicyID: "p", Version: "1", Family: "demo",
		Scope: "global", SubjectID: "*", Priority: 1, ValidFrom: now,
		SchemaVersion: 1, EvaluatorVersion: "v1",
		Configuration: json.RawMessage(`{"limit":1}`),
	}
	modern := legacy
	modern.AssignmentID = "modern"
	modern.EvaluatorVersion = "v2"
	modern.Configuration = json.RawMessage(`{"limit":"two"}`)

	modern.Priority = 2
	s, err := NewSnapshot(r, []Candidate{legacy, modern})
	if err != nil {
		t.Fatal(err)
	}

	selected, err := s.ResolveFamily(current, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil || selected.AssignmentID != "modern" {
		t.Fatalf("new resolve should prefer modern, got %+v err=%v", selected, err)
	}

	// Historical snapshot containing only the v1 assignment still compiles and
	// selects with the historical evaluator contract.
	s, err = NewSnapshot(r, []Candidate{legacy})
	if err != nil {
		t.Fatal(err)
	}

	histFamily, _ := r.Evaluator("demo", 1, "v1")
	got, err := s.ResolveFamily(histFamily, []Scope{{Type: "global", ID: "*"}}, nil, now)
	if err != nil || got.AssignmentID != "legacy" || got.EvaluatorVersion != "v1" {
		t.Fatalf("historical resolve must use v1, got %+v err=%v", got, err)
	}
}

func TestRegistry_RejectsHistoricalWithoutCurrent(t *testing.T) {
	t.Parallel()

	v1 := Family{
		Code:             "demo",
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Schema:           json.RawMessage(`{"type":"object"}`),
		Validate:         func(json.RawMessage) error { return nil },
	}
	if _, err := NewRegistryWithHistorical(nil, []Family{v1}); err == nil {
		t.Fatal("historical without current must fail")
	}
}
