package policymanagementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// EvidenceInput contains the exact selection and only business facts approved
// for audit. It must travel with the evaluated policy, not be recomputed.
type EvidenceInput struct {
	Family    string
	Selection dynamicpolicy.Selection
	Facts     map[string]any
}

type evidenceCandidate struct {
	AssignmentID     string `json:"assignment_id"`
	PolicyID         string `json:"policy_id"`
	Version          string `json:"policy_configuration_version"`
	Family           string `json:"family"`
	Scope            string `json:"scope"`
	SubjectID        string `json:"subject_id"`
	Priority         int    `json:"priority"`
	SchemaVersion    int    `json:"schema_version"`
	EvaluatorVersion string `json:"evaluator_version"`
}

type policyEvidence struct {
	Family           string                    `json:"family"`
	Composition      dynamicpolicy.Composition `json:"composition"`
	ScopePrecedence  []string                  `json:"scope_precedence"`
	SelectedAt       time.Time                 `json:"selection_timestamp"`
	Selected         []evidenceCandidate       `json:"selected"`
	Denied           bool                      `json:"denied"`
	Denying          []evidenceCandidate       `json:"denying,omitempty"`
	Facts            map[string]any            `json:"facts,omitempty"`
	OriginDecisionID *model.DecisionID         `json:"origin_decision_id,omitempty"`
}

type decisionEvidence struct {
	PolicyID    string           `json:"policy_id"`
	Version     string           `json:"policy_configuration_version"`
	EvaluatedAt time.Time        `json:"evaluation_timestamp"`
	ReasonCodes []string         `json:"reason_codes"`
	Policies    []policyEvidence `json:"policies"`
	Facts       map[string]any   `json:"facts,omitempty"`
}

func (r *Runtime) selectForEvidence(ctx context.Context, tx repo.Tx, family string, facts map[string]condition.Value, scopes ...dynamicpolicy.Scope) (dynamicpolicy.Candidate, EvidenceInput, error) {
	selection, err := r.Select(ctx, tx, family, facts, scopes...)
	return evidenceFromSelection(family, selection, err)
}

func evidenceFromSelection(family string, selection dynamicpolicy.Selection, err error) (dynamicpolicy.Candidate, EvidenceInput, error) {
	if err != nil {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, err
	}

	in := EvidenceInput{Family: family, Selection: selection}
	if selection.Denied {
		return dynamicpolicy.Candidate{}, in, cerr.Conflict(dynamicpolicy.ErrDenied)
	}

	if len(selection.Selected) != 1 {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}

	return selection.Selected[0], in, nil
}

func (in EvidenceInput) freeze() (policyEvidence, error) {
	s := in.Selection
	if in.Family == "" || s.EvaluatedAt.IsZero() || len(s.ScopePrecedence) == 0 || len(s.Selected) == 0 {
		return policyEvidence{}, fmt.Errorf("policy evidence requires the original evaluated selection")
	}

	entry := policyEvidence{
		Family: in.Family, Composition: s.Composition, ScopePrecedence: s.ScopePrecedence,
		SelectedAt: s.EvaluatedAt.UTC(), Denied: s.Denied, Facts: in.Facts,
	}
	add := func(candidates []dynamicpolicy.Candidate) ([]evidenceCandidate, error) {
		out := make([]evidenceCandidate, 0, len(candidates))
		for _, c := range candidates {
			if c.Family != in.Family || c.AssignmentID == "" || c.PolicyID == "" || c.Version == "" ||
				c.Scope == "" || c.SubjectID == "" || c.SchemaVersion < 1 || c.EvaluatorVersion == "" {
				return nil, fmt.Errorf("incomplete or inconsistent %s policy provenance", in.Family)
			}

			out = append(out, evidenceCandidate{
				c.AssignmentID, c.PolicyID, c.Version, c.Family, c.Scope, c.SubjectID,
				c.Priority, c.SchemaVersion, c.EvaluatorVersion,
			})
		}

		return out, nil
	}
	var err error
	entry.Selected, err = add(s.Selected)
	if err != nil {
		return policyEvidence{}, err
	}

	if s.Denied {
		if len(s.Denials) == 0 || s.Denying == nil {
			return policyEvidence{}, fmt.Errorf("policy denial evidence is missing its assignments")
		}

		entry.Denying, err = add(s.Denials)
	}

	return entry, err
}

// MarshalSelectionEvidence freezes an authoritative selection for a durable
// business event that is not itself a Decision, such as contract origination.
func MarshalSelectionEvidence(inputs ...EvidenceInput) (json.RawMessage, error) {
	const op = "policymanagementuc.MarshalSelectionEvidence"

	entries := make([]policyEvidence, 0, len(inputs))
	for _, input := range inputs {
		entry, err := input.freeze()
		if err != nil {
			return nil, fmt.Errorf("%s: freeze selection evidence: %w", op, err)
		}

		entries = append(entries, entry)
	}

	return json.Marshal(entries)
}

// RecordSelectionEvidence records one evidence document in the Decision's TX.
// It groups all contributing families on that Decision rather than creating a
// separate Decision per candidate or per installment.
func (r *Runtime) RecordSelectionEvidence(ctx context.Context, tx repo.Tx, d model.Decision, selections ...EvidenceInput) error {
	return r.RecordDecisionEvidence(
		ctx,
		tx,
		d,
		selections,
		HistoricalEvidence{},
	)
}

// RecordDecisionEvidence attaches live and inherited provenance to the same
// decision row, such as a checkout denied by a historic collections decision.
func (r *Runtime) RecordDecisionEvidence(ctx context.Context, tx repo.Tx, d model.Decision, selections []EvidenceInput, historical HistoricalEvidence) error {
	entries := make([]policyEvidence, 0, len(selections))
	for _, in := range selections {
		entry, err := in.freeze()
		if err != nil {
			return err
		}

		entries = append(entries, entry)
	}

	frozen, err := r.loadHistoricalEvidence(ctx, tx, historical)
	if err != nil {
		return err
	}

	return r.recordEvidence(
		ctx,
		tx,
		d,
		historical.Facts,
		append(entries, frozen...),
	)
}

// HistoricalEvidenceSource identifies the immutable decision that originally
// selected the governing assignment. The reference binds the stored selection
// to the actual historical evaluator used by the caller.
type HistoricalEvidenceSource struct {
	DecisionID model.DecisionID
	// Ref is the historical evaluator used by the caller. Leave it empty
	// only when the caller uses the outcome of an earlier Decision directly.
	Ref policy.Ref
}

// HistoricalEvidence describes the historical inputs that contributed to a business outcome.
type HistoricalEvidence struct {
	Family  string
	Sources []HistoricalEvidenceSource
	Facts   map[string]any
}

// WithHistoricalEvidence lets a governed business refusal carry historical
// contributors without changing the existing semantic error or public payload.
func WithHistoricalEvidence(err error, in HistoricalEvidence) error {
	if err == nil || len(in.Sources) == 0 {
		return err
	}

	return &historicalEvidenceError{err: err, evidence: in}
}

type historicalEvidenceError struct {
	err      error
	evidence HistoricalEvidence
}

func (e *historicalEvidenceError) Error() string { return e.err.Error() }
func (e *historicalEvidenceError) Unwrap() error { return e.err }

// HistoricalEvidenceFromError retrieves frozen policy references attached to a business denial.
func HistoricalEvidenceFromError(err error) HistoricalEvidence {
	var cause *historicalEvidenceError
	if errors.As(err, &cause) {
		return cause.evidence
	}

	return HistoricalEvidence{}
}

// RecordHistoricalEvidence copies the already recorded provenance of each
// contributing historical policy. It never consults today's assignments, and
// does not invent an assignment for a compiled evaluator.
func (r *Runtime) RecordHistoricalEvidence(ctx context.Context, tx repo.Tx, d model.Decision, input HistoricalEvidence) error {
	return r.RecordDecisionEvidence(
		ctx,
		tx,
		d,
		nil,
		input,
	)
}

func (r *Runtime) loadHistoricalEvidence(ctx context.Context, tx repo.Tx, input HistoricalEvidence) ([]policyEvidence, error) {
	seen := make(map[HistoricalEvidenceSource]bool)
	selectSources := make([]HistoricalEvidenceSource, 0, len(input.Sources))
	origins := make(map[model.DecisionID]bool)
	ids := make([]model.DecisionID, 0, len(input.Sources))
	for _, source := range input.Sources {
		if source.Ref.ID != "" {
			if _, err := uuid.Parse(source.Ref.ID); err != nil {
				continue // immutable compiled policy, no managed assignment
			}
		}

		if seen[source] {
			continue
		}

		seen[source] = true
		selectSources = append(selectSources, source)
		if !origins[source.DecisionID] {
			ids = append(ids, source.DecisionID)
			origins[source.DecisionID] = true
		}
	}

	var entries []policyEvidence
	if len(ids) == 0 {
		return nil, nil
	}

	storeQ := r.store.Tx(tx)
	rows, err := storeQ.OriginalDecisionEvidence(ctx, ids)
	if err != nil {
		return nil, err
	}

	priorByID := make(map[model.DecisionID]decisionEvidence, len(rows))
	for _, row := range rows {
		var prior decisionEvidence
		if err := json.Unmarshal(row.Evidence, &prior); err != nil {
			return nil, err
		}

		priorByID[row.DecisionID] = prior
	}

	type proofKey struct {
		origin     model.DecisionID
		assignment string
	}
	proofs := make(map[proofKey]bool, len(selectSources))
	for _, source := range selectSources {
		found := false
		prior := priorByID[source.DecisionID]
		for _, entry := range prior.Policies {
			if entry.Family != input.Family || (source.Ref.ID != "" && !entry.matches(source.Ref)) || len(entry.Selected) == 0 {
				continue
			}

			if entry.OriginDecisionID == nil {
				id := source.DecisionID
				entry.OriginDecisionID = &id
			}

			found = true
			key := proofKey{origin: *entry.OriginDecisionID, assignment: entry.Selected[0].AssignmentID}
			if !proofs[key] {
				entries = append(entries, entry)
				proofs[key] = true
			}
		}

		if !found && source.Ref.ID != "" {
			return nil, fmt.Errorf("missing frozen %s assignment evidence for decision %s and policy %s", input.Family, source.DecisionID, source.Ref)
		}
	}

	return entries, nil
}

func (p policyEvidence) matches(ref policy.Ref) bool {
	for _, c := range p.Selected {
		if c.PolicyID == ref.ID && c.Version == ref.Version {
			return true
		}
	}

	return false
}

func (r *Runtime) recordEvidence(ctx context.Context, tx repo.Tx, d model.Decision, facts map[string]any, entries []policyEvidence) error {
	primary := evidenceCandidate{}
	for _, entry := range entries {
		for _, c := range entry.Selected {
			if c.PolicyID == d.PolicyID && c.Version == d.PolicyVersion {
				primary = c
				break
			}
		}

		if primary.PolicyID != "" {
			break
		}
	}

	if primary.PolicyID == "" {
		if _, err := uuid.Parse(d.PolicyID); err == nil {
			return fmt.Errorf("managed decision %s has no matching evaluator evidence", d.ID)
		}

		if len(entries) == 0 {
			return nil
		}

		// A historical decision may be governed by a compiled policy while
		// other obligations use managed assignments. Record those too.
		primary.Family, primary.EvaluatorVersion = entries[0].Family, d.PolicyVersion
	}

	evaluatedAt := d.DecidedAt.UTC()
	if evaluatedAt.IsZero() || len(d.ReasonCodes) == 0 {
		return fmt.Errorf("managed decision %s requires an evaluation instant and reason codes", d.ID)
	}

	raw, err := json.Marshal(decisionEvidence{
		PolicyID: d.PolicyID, Version: d.PolicyVersion, EvaluatedAt: evaluatedAt,
		ReasonCodes: d.ReasonCodes, Policies: entries, Facts: facts,
	})
	if err != nil {
		return err
	}

	outcome := "passed"
	if d.Outcome == model.DeniedDecisionOutcome {
		outcome = "failed"
	}

	for _, entry := range entries {
		if entry.Denied && entry.OriginDecisionID == nil {
			if d.Outcome != model.DeniedDecisionOutcome {
				return fmt.Errorf("denying policy evidence requires a denied decision")
			}

			outcome = "failed"
		}
	}

	q := r.store.Tx(tx)
	for i, reason := range d.ReasonCodes {
		if err := q.InsertDecisionReason(ctx, model.DecisionReason{
			DecisionID: d.ID, Sequence: i + 1, Code: reason,
			RuleCode: primary.Family, RuleVersion: primary.EvaluatorVersion,
			Outcome: outcome, Evidence: raw, CreatedAt: evaluatedAt,
		}); err != nil {
			return err
		}
	}

	return nil
}

// RecordCreditAllocationDenial records an explicit, versioned allocation rule
// denial. Allocation rules are not managed policy assignments; preserving the
// real rule version avoids fabricating a Dynamic Policy candidate.
func (r *Runtime) RecordCreditAllocationDenial(ctx context.Context, tx repo.Tx, d model.Decision, request model.CreditRequest, rule model.CreditAllocationRule) error {
	version := fmt.Sprint(rule.Version)
	if r == nil || rule.Strategy != model.DenyCreditAllocationStrategy || rule.ID.IsZero() || rule.Version < 1 ||
		d.PolicyID != rule.ID.String() || d.PolicyVersion != version || d.Outcome != model.DeniedDecisionOutcome ||
		len(d.ReasonCodes) != 1 || d.ReasonCodes[0] != model.CreditRequestAllocationDeniedReason ||
		request.CreditKind != rule.CreditKind || request.Currency != rule.Currency {
		return fmt.Errorf("explicit allocation denial requires its evaluated rule")
	}

	at := d.DecidedAt.UTC()
	raw, err := json.Marshal(map[string]any{
		"allocation_rule_id": rule.ID, "allocation_rule_version": rule.Version, "allocation_scope": rule.Scope,
		"credit_kind": request.CreditKind, "currency": request.Currency, "request_id": request.ID,
		"evaluation_timestamp": at, "reason_codes": d.ReasonCodes,
	})
	if err != nil {
		return err
	}

	storeQ2 := r.store.Tx(tx)
	return storeQ2.InsertDecisionReason(ctx, model.DecisionReason{
		DecisionID: d.ID, Sequence: 1, Code: d.ReasonCodes[0], RuleCode: "credit_allocation",
		RuleVersion: version, Outcome: "failed", Evidence: raw, CreatedAt: at,
	})
}

// DecisionEvidence returns only recorded evidence for an existing decision.
// The HTTP resource requires the existing DecisionsReadAny permission.
func (uc *UseCase) DecisionEvidence(ctx context.Context, id model.DecisionID) (out []model.DecisionReason, err error) {
	err = uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		decisionsQ := uc.decisions.Conn(c)
		if _, e := decisionsQ.GetByID(ctx, id); e != nil {
			return e
		}

		policiesQ := uc.policies.Conn(c)
		out, err = policiesQ.ListDecisionReasons(ctx, id)
		return err
	})
	if err == nil && out == nil {
		out = []model.DecisionReason{}
	}

	return
}
