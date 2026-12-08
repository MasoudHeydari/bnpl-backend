package policymanagementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RuntimeSimulationInput evaluates a Family against active assignments, with an
// optional unpublished draft overlaid into one partition. It never writes
// Decisions, Assignments, Contracts, Payments, or Financial Core state, and it
// never mutates the Runtime cache.
type RuntimeSimulationInput struct {
	Facts map[string]json.RawMessage `json:"facts,omitempty"`
	// EvaluationAt selects which assignment intervals are effective. Zero uses
	// the injected clock.
	EvaluationAt time.Time `json:"evaluation_at,omitempty"`
	// Scopes are the applicable partitions from trusted domain facts.
	Scopes []dynamicpolicy.Scope `json:"scopes,omitempty"`
	// Draft overlays one hypothetical unpublished assignment into Scope/Subject.
	Draft *RuntimeSimulationDraft `json:"draft,omitempty"`
}

// RuntimeSimulationDraft is a hypothetical assignment that participates in
// selection without being persisted.
type RuntimeSimulationDraft struct {
	Scope         string          `json:"scope"`
	SubjectID     string          `json:"subject_id"`
	Priority      int             `json:"priority"`
	Configuration json.RawMessage `json:"configuration"`
	Conditions    json.RawMessage `json:"conditions"`
}

// RuntimeSimulationResult reports selection against live assignments (+ draft).
type RuntimeSimulationResult struct {
	Family          string               `json:"family"`
	Composition     string               `json:"composition"`
	ScopePrecedence []string             `json:"scope_precedence"`
	Matched         []SimulationExamined `json:"matched,omitempty"`
	NotMatched      []SimulationExamined `json:"not_matched,omitempty"`
	Selected        []SimulationExamined `json:"selected,omitempty"`
	Denied          bool                 `json:"denied"`
	SelectedReason  string               `json:"selected_reason,omitempty"`
	Output          json.RawMessage      `json:"output,omitempty"`
	Shadowed        []SimulationExamined `json:"shadowed,omitempty"`
}

// SimulationExamined describes one candidate considered during simulation.
type SimulationExamined struct {
	AssignmentID string `json:"assignment_id,omitempty"`
	PolicyID     string `json:"policy_id,omitempty"`
	Version      string `json:"version,omitempty"`
	Scope        string `json:"scope"`
	SubjectID    string `json:"subject_id"`
	Priority     int    `json:"priority"`
	Matched      bool   `json:"matched"`
	Reason       string `json:"reason"`
	Draft        bool   `json:"draft,omitempty"`
}

// SimulateRuntime runs the production Snapshot.Select path against current
// durable candidates plus an optional draft overlay.
func (uc *UseCase) SimulateRuntime(ctx context.Context, family string, in RuntimeSimulationInput) (RuntimeSimulationResult, error) {
	const op = "policymanagementuc.UseCase.SimulateRuntime"

	f, ok := uc.registry.Family(family)
	if !ok {
		return RuntimeSimulationResult{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown policy family", op))
	}

	facts, err := decodeSimulationFacts(f, in.Facts)
	if err != nil {
		return RuntimeSimulationResult{}, err
	}

	now := in.EvaluationAt
	if now.IsZero() {
		now = uc.clock.Now()
	}

	var candidates []dynamicpolicy.Candidate
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.policies.Conn(conn)
		applicable := normalizeSimulationScopes(f, in.Scopes)
		for _, scope := range applicable {
			rows, e := q.RuntimeCandidates(ctx, family, scope.Type, scope.ID, now)
			if e != nil {
				return e
			}
			if len(rows) > dynamicpolicy.MaxCandidatesPerPartition {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: candidate limit exceeded", op))
			}
			for _, row := range rows {
				var expr *condition.Expression
				if e := json.Unmarshal(row.Conditions, &expr); e != nil {
					return e
				}
				candidates = append(candidates, dynamicpolicy.Candidate{
					AssignmentID:     row.ID.String(),
					PolicyID:         row.PolicyID,
					Version:          row.PolicyVersion,
					Family:           row.Family,
					Scope:            row.Scope,
					SubjectID:        row.SubjectID,
					Priority:         row.Priority,
					ValidFrom:        row.ValidFrom,
					ValidUntil:       row.ValidUntil,
					SchemaVersion:    row.SchemaVersion,
					EvaluatorVersion: row.EvaluatorVersion,
					Configuration:    row.Configuration,
					Conditions:       expr,
				})
			}
		}
		return nil
	})
	if err != nil {
		return RuntimeSimulationResult{}, err
	}

	examinedBefore := make([]SimulationExamined, 0, len(candidates)+1)
	for _, c := range candidates {
		examinedBefore = append(examinedBefore, examinedFromCandidate(c, false, ""))
	}

	if in.Draft != nil {
		draftCand, e := uc.compileDraftCandidate(f, family, *in.Draft, now)
		if e != nil {
			return RuntimeSimulationResult{}, e
		}
		candidates = append(candidates, draftCand)
		examinedBefore = append(examinedBefore, examinedFromCandidate(draftCand, true, "hypothetical draft overlay"))
	}

	snapshot, err := dynamicpolicy.NewSnapshot(uc.registry, candidates)
	if err != nil {
		return RuntimeSimulationResult{}, cerr.InvalidArgument(err)
	}

	applicable := normalizeSimulationScopes(f, in.Scopes)
	selection, err := snapshot.Select(f, applicable, facts, now)
	result := RuntimeSimulationResult{
		Family:          family,
		Composition:     string(dynamicpolicy.NormalizeComposition(f.Composition)),
		ScopePrecedence: append([]string(nil), f.ScopePrecedence...),
		Denied:          selection.Denied,
	}
	if err != nil {
		if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
			result.SelectedReason = "no matching assignment"
			result.NotMatched = examinedBefore
			return result, nil
		}

		if errors.Is(err, dynamicpolicy.ErrConflict) {
			result.SelectedReason = "ambiguous priority inside a scope"
			result.Matched = examinedBefore
			return result, nil
		}

		return RuntimeSimulationResult{}, cerr.ServiceUnavailable(err)
	}

	selectedIDs := map[string]bool{}
	for _, c := range selection.Selected {
		ex := examinedFromCandidate(c, c.AssignmentID == simulationDraftAssignmentID, "selected by composition")
		ex.Matched = true
		result.Selected = append(result.Selected, ex)
		selectedIDs[c.AssignmentID] = true
		result.Matched = append(result.Matched, ex)
	}
	if selection.Denied && selection.Denying != nil {
		result.SelectedReason = "deny_overrides selected an explicit deny"
	} else {
		result.SelectedReason = "composition selected the reported candidate(s)"
	}

	for _, ex := range examinedBefore {
		if selectedIDs[ex.AssignmentID] {
			continue
		}
		// Re-check match for reporting; selection already applied production rules.
		ex.Reason = "not selected"
		result.Shadowed = append(result.Shadowed, ex)
	}

	if len(selection.Selected) == 1 && !selection.Denied {
		output, _, e := uc.evaluateSimulation(family, selection.Selected[0].Configuration, in.Facts)
		if e != nil {
			return RuntimeSimulationResult{}, e
		}
		result.Output = output
	}

	return result, nil
}

const simulationDraftAssignmentID = "draft:simulation"

func (uc *UseCase) compileDraftCandidate(
	f dynamicpolicy.Family,
	family string,
	draft RuntimeSimulationDraft,
	now time.Time,
) (dynamicpolicy.Candidate, error) {
	const op = "policymanagementuc.compileDraftCandidate"

	if draft.Scope == "" {
		draft.Scope = "global"
		draft.SubjectID = "*"
	}
	allowed := false
	for _, scope := range f.Scopes {
		if scope == draft.Scope {
			allowed = true
			break
		}
	}
	if !allowed || draft.SubjectID == "" {
		return dynamicpolicy.Candidate{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid draft scope", op))
	}
	if _, err := uc.Validate(family, draft.Configuration, draft.Conditions); err != nil {
		return dynamicpolicy.Candidate{}, err
	}
	var expr *condition.Expression
	if len(draft.Conditions) > 0 && string(draft.Conditions) != "null" {
		if err := json.Unmarshal(draft.Conditions, &expr); err != nil {
			return dynamicpolicy.Candidate{}, cerr.InvalidArgument(err)
		}
	}
	return dynamicpolicy.Candidate{
		AssignmentID:     simulationDraftAssignmentID,
		PolicyID:         uuid.Nil.String(),
		Version:          "draft",
		Family:           family,
		Scope:            draft.Scope,
		SubjectID:        draft.SubjectID,
		Priority:         draft.Priority,
		ValidFrom:        now,
		SchemaVersion:    f.SchemaVersion,
		EvaluatorVersion: f.EvaluatorVersion,
		Configuration:    append(json.RawMessage(nil), draft.Configuration...),
		Conditions:       expr,
	}, nil
}

func normalizeSimulationScopes(f dynamicpolicy.Family, scopes []dynamicpolicy.Scope) []dynamicpolicy.Scope {
	out := []dynamicpolicy.Scope{{Type: "global", ID: "*"}}
	seen := map[string]bool{"global": true}
	for _, scope := range scopes {
		if scope.Type == "" || scope.ID == "" || scope.Type == "global" || seen[scope.Type] {
			continue
		}
		allowed := false
		for _, supported := range f.Scopes {
			if supported == scope.Type {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		seen[scope.Type] = true
		out = append(out, scope)
	}
	return out
}

func examinedFromCandidate(c dynamicpolicy.Candidate, draft bool, reason string) SimulationExamined {
	return SimulationExamined{
		AssignmentID: c.AssignmentID,
		PolicyID:     c.PolicyID,
		Version:      c.Version,
		Scope:        c.Scope,
		SubjectID:    c.SubjectID,
		Priority:     c.Priority,
		Draft:        draft,
		Reason:       reason,
	}
}
