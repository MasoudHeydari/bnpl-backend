package policymanagementuc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RecordEvidence attaches controlled domain reason codes to a newly persisted
// significant decision. It does not create another Decision or store PII.
// Callers provide only bounded, explicitly selected facts in the same TX.
// The Runtime is mandatory; only decisions that reference a compiled
// (non-UUID) policy identity skip the insert, because those never have managed
// evidence.
func (r *Runtime) RecordEvidence(ctx context.Context, tx repo.Tx, d model.Decision, family string, facts map[string]any, now time.Time) error {
	// Compiled (non-UUID) policy identities are static/legacy fixtures and do
	// not carry managed evidence; nothing is written for them.
	if _, err := uuid.Parse(d.PolicyID); err != nil {
		return nil
	}

	facts["policy_id"] = d.PolicyID
	facts["policy_version"] = d.PolicyVersion
	raw, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	outcome := "passed"
	if d.Outcome == model.DeniedDecisionOutcome {
		outcome = "failed"
	}
	q := r.store.Tx(tx)
	for i, reason := range d.ReasonCodes {
		if err := q.InsertDecisionReason(ctx, model.DecisionReason{DecisionID: d.ID, Sequence: i + 1, Code: reason, RuleCode: family, RuleVersion: d.PolicyVersion, Outcome: outcome, Evidence: raw, CreatedAt: now}); err != nil {
			return err
		}
	}
	return nil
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
