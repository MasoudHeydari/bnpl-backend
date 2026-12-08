package policymanagementuc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// EvidenceInput is the controlled provenance attached to one significant
// Decision that selected managed policies. Callers must not put unnecessary
// PII into Facts.
type EvidenceInput struct {
	Family      string
	Selection   dynamicpolicy.Selection
	Composition dynamicpolicy.Composition
	EvaluatedAt time.Time
	// Facts are bounded, typed business inputs that influenced selection.
	Facts map[string]any
	// ReasonCodes are domain outcome codes already on the Decision.
}

// RecordCandidateEvidence records provenance for an exclusive Resolve result.
func (r *Runtime) RecordCandidateEvidence(
	ctx context.Context,
	tx repo.Tx,
	d model.Decision,
	family string,
	candidate dynamicpolicy.Candidate,
	composition dynamicpolicy.Composition,
	facts map[string]any,
	now time.Time,
) error {
	selection := dynamicpolicy.Selection{
		Composition: composition,
		Selected:    []dynamicpolicy.Candidate{candidate},
	}
	return r.RecordSelectionEvidence(ctx, tx, d, EvidenceInput{
		Family:      family,
		Selection:   selection,
		Composition: composition,
		EvaluatedAt: now,
		Facts:       facts,
	})
}

// RecordSelectionEvidence attaches controlled domain reason codes and
// selection provenance to a newly persisted significant decision. It does not
// create another Decision. Evidence is written in the same TX as the Decision
// and must never be reconstructed later from the current Policy Catalog.
func (r *Runtime) RecordSelectionEvidence(
	ctx context.Context,
	tx repo.Tx,
	d model.Decision,
	in EvidenceInput,
) error {
	// Compiled (non-UUID) policy identities are static/legacy fixtures and do
	// not carry managed evidence; nothing is written for them.
	if _, err := uuid.Parse(d.PolicyID); err != nil {
		return nil
	}

	evidence := map[string]any{}
	for k, v := range in.Facts {
		evidence[k] = v
	}

	evidence["policy_id"] = d.PolicyID
	evidence["policy_configuration_version"] = d.PolicyVersion
	evidence["family"] = in.Family
	evidence["composition"] = string(dynamicpolicy.NormalizeComposition(in.Composition))
	if !in.EvaluatedAt.IsZero() {
		evidence["evaluation_timestamp"] = in.EvaluatedAt.UTC()
	}

	familyDef, ok := r.registry.Family(in.Family)
	if ok {
		evidence["scope_precedence"] = append([]string(nil), familyDef.ScopePrecedence...)
	}

	selected := make([]map[string]any, 0, len(in.Selection.Selected))
	for _, c := range in.Selection.Selected {
		selected = append(selected, candidateEvidence(c))
	}
	evidence["selected"] = selected
	evidence["denied"] = in.Selection.Denied
	if in.Selection.Denying != nil {
		evidence["denying"] = candidateEvidence(*in.Selection.Denying)
	}

	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	outcome := "passed"
	if d.Outcome == model.DeniedDecisionOutcome || in.Selection.Denied {
		outcome = "failed"
	}
	q := r.store.Tx(tx)
	for i, reason := range d.ReasonCodes {
		// RuleVersion stores the Policy Configuration Version for the Decision
		// reference. EvaluatorVersion lives in evidence JSON, not RuleVersion.
		if err := q.InsertDecisionReason(ctx, model.DecisionReason{
			DecisionID:  d.ID,
			Sequence:    i + 1,
			Code:        reason,
			RuleCode:    in.Family,
			RuleVersion: d.PolicyVersion,
			Outcome:     outcome,
			Evidence:    raw,
			CreatedAt:   in.EvaluatedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

func candidateEvidence(c dynamicpolicy.Candidate) map[string]any {
	return map[string]any{
		"assignment_id":                c.AssignmentID,
		"policy_id":                    c.PolicyID,
		"policy_configuration_version": c.Version,
		"family":                       c.Family,
		"scope":                        c.Scope,
		"subject_id":                   c.SubjectID,
		"priority":                     c.Priority,
		"schema_version":               c.SchemaVersion,
		"evaluator_version":            c.EvaluatorVersion,
	}
}

// RecordEvidence is the legacy exclusive-path helper. Prefer
// RecordCandidateEvidence / RecordSelectionEvidence for new callers.
func (r *Runtime) RecordEvidence(ctx context.Context, tx repo.Tx, d model.Decision, family string, facts map[string]any, now time.Time) error {
	return r.RecordSelectionEvidence(ctx, tx, d, EvidenceInput{
		Family:      family,
		Composition: dynamicpolicy.CompositionFirstMatch,
		EvaluatedAt: now,
		Facts:       facts,
		Selection: dynamicpolicy.Selection{
			Composition: dynamicpolicy.CompositionFirstMatch,
			Selected: []dynamicpolicy.Candidate{{
				PolicyID: d.PolicyID,
				Version:  d.PolicyVersion,
				Family:   family,
			}},
		},
	})
}

// DecisionEvidence returns only recorded evidence for an existing decision.
// The HTTP resource requires the existing DecisionsReadAny permission.
func (uc *UseCase) DecisionEvidence(ctx context.Context, id model.DecisionID) (out []model.DecisionReason, err error) {
	err = uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		if _, e := uc.decisions.Conn(c).GetByID(ctx, id); e != nil {
			return e
		}
		out, err = uc.policies.Conn(c).ListDecisionReasons(ctx, id)
		return err
	})
	if err == nil && out == nil {
		out = []model.DecisionReason{}
	}
	return
}
