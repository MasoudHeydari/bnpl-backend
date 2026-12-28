package policymanagementuc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase validates configuration and commits lifecycle changes together with
// significant governance decisions. Explicit command IDs make retries safe.
type UseCase struct {
	pool      repo.Pool
	policies  repo.ManagedPolicy
	decisions repo.Decision
	clock     clock.Clock
	registry  *dynamicpolicy.Registry
}

func New(pool repo.Pool, policies repo.ManagedPolicy, decisions repo.Decision, clk clock.Clock, registry *dynamicpolicy.Registry) (*UseCase, error) {
	if pool == nil || policies == nil || decisions == nil || clk == nil || registry == nil {
		return nil, fmt.Errorf("policymanagementuc.New: all dependencies required")
	}

	return &UseCase{pool: pool, policies: policies, decisions: decisions, clock: clk, registry: registry}, nil
}

// FamilyDescription is the UI-facing schema; no executable code is exposed.
type FamilyDescription struct {
	Code             string                    `json:"code"`
	SchemaVersion    int                       `json:"schema_version"`
	EvaluatorVersion string                    `json:"evaluator_version"`
	Schema           json.RawMessage           `json:"schema"`
	Facts            map[string]condition.Kind `json:"facts"`
	Scopes           []string                  `json:"scopes"`
	// Composition is the code-owned selection strategy declared by the family
	// (first_match, collect_matches or deny_overrides). Admins cannot change it.
	Composition string `json:"composition"`
	// ScopePrecedence is the code-owned ranking of scopes from highest to lowest.
	// Admins manage priority only inside one scope/subject.
	ScopePrecedence []string `json:"scope_precedence"`
}

// Registry exposes the runtime policy-family definitions.
func (uc *UseCase) Registry() *dynamicpolicy.Registry { return uc.registry }
func (uc *UseCase) read(ctx context.Context, fn func(context.Context, repo.ManagedPolicyReader) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		policiesQ := uc.policies.Conn(c)

		return fn(ctx, policiesQ)
	})
}
func (uc *UseCase) tx(ctx context.Context, family string, fn func(context.Context, repo.Tx, repo.ManagedPolicyTx) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, t repo.Tx) error {
			q := uc.policies.Tx(t)
			if err := q.LockFamily(ctx, family, true); err != nil {
				return err
			}

			return fn(ctx, t, q)
		})
	})
}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

type VersionInput struct {
	CommandID        uuid.UUID       `json:"command_id,omitempty"`
	ID               uuid.UUID       `json:"id"`
	Version          int             `json:"version"`
	Configuration    json.RawMessage `json:"configuration"`
	Conditions       json.RawMessage `json:"conditions"`
	ExpectedRevision int             `json:"expected_revision,omitempty"`
}

func canonical(raw json.RawMessage) string {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return ""
	}

	b, _ := json.Marshal(v)
	return string(b)
}
func normalizeConditions(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}

	return raw
}
func (uc *UseCase) policy(ctx context.Context, id uuid.UUID) (out model.ManagedPolicy, err error) {
	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.GetPolicy(ctx, id)
		return err
	})
	return
}

func validReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 512 }

func (uc *UseCase) record(
	ctx context.Context,
	t repo.Tx,
	q repo.ManagedPolicyTx,
	target model.DecisionTargetType,
	id uuid.UUID,
	policyID string,
	version string,
	actor uuid.UUID,
	code string,
	reason string,
	evidence map[string]any,
	now time.Time,
) error {
	decisionsQ := uc.decisions.Tx(t)
	d, err := decisionsQ.Create(
		ctx,
		model.PolicyGovernanceDecisionType,
		target,
		id,
		model.ApprovedDecisionOutcome,
		[]string{code},
		policyID,
		version,
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actor,
		nil,
		nil,
		nil,
		now,
		now,
		"",
		"",
	)
	if err != nil {
		return err
	}

	evidence["reason"] = reason
	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}

	return q.InsertDecisionReason(ctx, model.DecisionReason{DecisionID: d.ID, Sequence: 1, Code: code, RuleCode: "policy_governance", RuleVersion: "v1", Outcome: "passed", Evidence: raw, CreatedAt: now})
}
