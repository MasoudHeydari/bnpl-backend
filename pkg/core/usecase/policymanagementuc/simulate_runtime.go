package policymanagementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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
	NotEvaluated    []SimulationExamined `json:"not_evaluated,omitempty"`
	NotEffective    []SimulationExamined `json:"not_effective,omitempty"`
	Conflicts       []SimulationExamined `json:"conflicts,omitempty"`
	Denials         []SimulationExamined `json:"denials,omitempty"`
	Outputs         []SimulationOutput   `json:"outputs,omitempty"`
}

// SimulationOutput associates a versioned evaluator result with its candidate.
type SimulationOutput struct {
	AssignmentID string          `json:"assignment_id"`
	Output       json.RawMessage `json:"output,omitempty"`
}

// SimulationExamined describes one candidate considered during simulation.
type SimulationExamined struct {
	AssignmentID     string `json:"assignment_id,omitempty"`
	PolicyID         string `json:"policy_id,omitempty"`
	Version          string `json:"version,omitempty"`
	Scope            string `json:"scope"`
	SubjectID        string `json:"subject_id"`
	Priority         int    `json:"priority"`
	Matched          bool   `json:"matched"`
	Reason           string `json:"reason"`
	Status           string `json:"status"`
	SchemaVersion    int    `json:"schema_version"`
	EvaluatorVersion string `json:"evaluator_version"`
	Draft            bool   `json:"draft,omitempty"`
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

	clockNow := uc.clock.Now()
	now := in.EvaluationAt
	if now.IsZero() {
		now = clockNow
	}

	applicable, err := normalizeSimulationScopes(f, in.Scopes)
	if err != nil {
		return RuntimeSimulationResult{}, err
	}

	var draft *dynamicpolicy.Candidate
	if in.Draft != nil {
		candidate, e := uc.compileDraftCandidate(f, family, *in.Draft, now)
		if e != nil {
			return RuntimeSimulationResult{}, e
		}

		if !slices.Contains(applicable, dynamicpolicy.Scope{Type: candidate.Scope, ID: candidate.SubjectID}) {
			return RuntimeSimulationResult{}, cerr.InvalidArgument(fmt.Errorf("%s: draft scope is not applicable", op))
		}

		draft = &candidate
	}

	var candidates []dynamicpolicy.Candidate
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.policies.Tx(tx)
			if e := q.LockFamily(ctx, family, false); e != nil {
				return e
			}

			for _, scope := range applicable {
				if scope.Type != "global" {
					exists, e := q.ScopeExists(ctx, scope.Type, scope.ID)
					if e != nil {
						return e
					}

					if !exists {
						return cerr.InvalidArgument(fmt.Errorf("%s: scope subject does not exist", op))
					}
				}

				loadAt := clockNow
				if now.Before(loadAt) {
					loadAt = now
				}

				rows, e := q.RuntimeCandidates(
					ctx,
					family,
					scope.Type,
					scope.ID,
					loadAt,
				)
				if e != nil {
					return e
				}

				if len(rows) > dynamicpolicy.MaxCandidatesPerPartition {
					return cerr.ServiceUnavailable(fmt.Errorf("%s: candidate limit exceeded", op))
				}

				// The read uses the earlier of the live and requested clocks,
				// so its bounded set includes every candidate counted at write time.
				if draft != nil && draft.Scope == scope.Type && draft.SubjectID == scope.ID && len(rows) >= dynamicpolicy.MaxCandidatesPerPartition {
					return cerr.InvalidArgument(fmt.Errorf("%s: draft exceeds partition capacity", op))
				}

				candidates, e = appendPolicyCandidates(candidates, rows)
				if e != nil {
					return e
				}
			}

			return nil
		})
	})
	if err != nil {
		return RuntimeSimulationResult{}, err
	}

	if draft != nil {
		candidates = append(candidates, *draft)
	}

	snapshot, err := dynamicpolicy.NewSnapshot(uc.registry, candidates)
	if err != nil {
		return RuntimeSimulationResult{}, cerr.ServiceUnavailable(err)
	}

	return uc.simulationResult(
		f,
		snapshot,
		applicable,
		facts,
		in.Facts,
		now,
	)
}

func (uc *UseCase) simulationResult(f dynamicpolicy.Family, snapshot *dynamicpolicy.Snapshot, applicable []dynamicpolicy.Scope,
	facts map[string]condition.Value, rawFacts map[string]json.RawMessage, now time.Time) (RuntimeSimulationResult, error) {
	selection, trace, err := snapshot.Trace(f, applicable, facts, now)
	result := RuntimeSimulationResult{Family: f.Code, Composition: string(selection.Composition), ScopePrecedence: selection.ScopePrecedence, Denied: selection.Denied}
	switch {
	case errors.Is(err, dynamicpolicy.ErrNotConfigured):
		result.SelectedReason = "no matching assignment"

	case errors.Is(err, dynamicpolicy.ErrConflict):
		result.SelectedReason = "ambiguous priority inside a scope"

	case err != nil:
		return RuntimeSimulationResult{}, cerr.ServiceUnavailable(err)

	case selection.Denied:
		result.SelectedReason = "deny_overrides selected an explicit deny"

	default:
		result.SelectedReason = "composition selected the reported candidate(s)"
	}

	selected, denied, conflicting := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range selection.Selected {
		selected[c.AssignmentID] = true
	}

	for _, c := range selection.Denials {
		denied[c.AssignmentID] = true
	}

	for _, c := range trace.Conflicting {
		conflicting[c.AssignmentID] = true
	}

	for _, entry := range trace.Entries {
		c := entry.Candidate
		ex := examinedFromCandidate(c, c.AssignmentID == simulationDraftAssignmentID, entry.Status)
		ex.Status = entry.Status
		switch entry.Status {
		case "not_effective":
			result.NotEffective = append(result.NotEffective, ex)

		case "not_evaluated":
			result.NotEvaluated = append(result.NotEvaluated, ex)

		case "not_matched":
			result.NotMatched = append(result.NotMatched, ex)

		case "matched":
			ex.Matched = true
			switch {
			case conflicting[c.AssignmentID]:
				ex.Status = "conflict"
				result.Conflicts = append(result.Conflicts, ex)

			case denied[c.AssignmentID]:
				ex.Status = "denied"
				result.Denials = append(result.Denials, ex)

			case selected[c.AssignmentID]:
				ex.Status = "selected"

			case err == nil:
				ex.Status = "shadowed"
				result.Shadowed = append(result.Shadowed, ex)
			}

			if selected[c.AssignmentID] {
				result.Selected = append(result.Selected, ex)
			}

			result.Matched = append(result.Matched, ex)
		}
	}

	if !selection.Denied {
		for _, candidate := range selection.Selected {
			output, _, e := uc.evaluateCandidateSimulation(candidate, rawFacts)
			if e != nil {
				return RuntimeSimulationResult{}, e
			}

			result.Outputs = append(result.Outputs, SimulationOutput{AssignmentID: candidate.AssignmentID, Output: output})
		}

		if len(result.Outputs) == 1 && selection.Composition != dynamicpolicy.CompositionCollectMatches {
			result.Output = result.Outputs[0].Output
		}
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
	}

	if draft.Scope == "global" && draft.SubjectID == "" {
		draft.SubjectID = "*"
	}

	allowed := false
	for _, scope := range f.Scopes {
		if scope == draft.Scope {
			allowed = true
			break
		}
	}

	if !allowed || !validSimulationSubject(draft.Scope, draft.SubjectID) || draft.Priority < -100000 || draft.Priority > 100000 {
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

func normalizeSimulationScopes(f dynamicpolicy.Family, scopes []dynamicpolicy.Scope) ([]dynamicpolicy.Scope, error) {
	global := dynamicpolicy.Scope{Type: "global", ID: "*"}
	out := []dynamicpolicy.Scope{global}
	seen := map[dynamicpolicy.Scope]bool{global: true}
	for _, scope := range scopes {
		if !slices.Contains(f.Scopes, scope.Type) || !validSimulationSubject(scope.Type, scope.ID) {
			return nil, cerr.InvalidArgument(fmt.Errorf("invalid simulation scope or subject"))
		}

		if !seen[scope] {
			seen[scope] = true
			out = append(out, scope)
		}
	}

	if err := dynamicpolicy.ValidateUnambiguousScopes(out); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	return out, nil
}

func validSimulationSubject(scope, subject string) bool {
	switch scope {
	case "global":
		return subject == "*"

	case dynamicpolicy.SalesChannelTypeScope:
		return model.SalesChannelKind(subject).IsOnline()

	case "credit_owner", "merchant_profile", dynamicpolicy.AcceptancePointScope:
		id, e := uuid.Parse(subject)
		return e == nil && id != uuid.Nil && id.String() == subject

	default:
		return subject != "" && subject != "*" && strings.TrimSpace(subject) == subject
	}
}

func examinedFromCandidate(c dynamicpolicy.Candidate, draft bool, reason string) SimulationExamined {
	return SimulationExamined{
		AssignmentID:     c.AssignmentID,
		PolicyID:         c.PolicyID,
		Version:          c.Version,
		Scope:            c.Scope,
		SubjectID:        c.SubjectID,
		Priority:         c.Priority,
		Draft:            draft,
		Reason:           reason,
		SchemaVersion:    c.SchemaVersion,
		EvaluatorVersion: c.EvaluatorVersion,
	}
}
