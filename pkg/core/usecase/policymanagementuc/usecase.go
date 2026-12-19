package policymanagementuc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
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

func (uc *UseCase) Families() []FamilyDescription {
	out := []FamilyDescription{}
	for _, f := range uc.registry.Families() {
		out = append(out, FamilyDescription{
			Code:             f.Code,
			SchemaVersion:    f.SchemaVersion,
			EvaluatorVersion: f.EvaluatorVersion,
			Schema:           f.Schema,
			Facts:            f.Fields,
			Scopes:           f.Scopes,
			ScopePrecedence:  append([]string(nil), f.ScopePrecedence...),
			Composition:      string(f.Composition),
		})
	}

	return out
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

type DefinitionInput struct {
	ID     uuid.UUID `json:"id"`
	Family string    `json:"family"`
	Code   string    `json:"code"`
	Name   string    `json:"name"`
}

func (uc *UseCase) CreatePolicy(ctx context.Context, in DefinitionInput, actor uuid.UUID) (out model.ManagedPolicy, err error) {
	if in.ID == uuid.Nil || actor == uuid.Nil || !codePattern.MatchString(in.Code) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 {
		return out, cerr.InvalidArgument(fmt.Errorf("invalid policy definition"))
	}

	if _, ok := uc.registry.Family(in.Family); !ok {
		return out, cerr.InvalidArgument(fmt.Errorf("unsupported family"))
	}

	err = uc.tx(ctx, in.Family, func(ctx context.Context, _ repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"create_policy",
			in.ID,
			actor,
			uuid.Nil,
			in,
			&out,
			func() error {
				existing, e := q.GetPolicy(ctx, in.ID)
				if e == nil {
					if existing.Family != in.Family || existing.Code != in.Code || existing.Name != in.Name || existing.CreatedBy != actor {
						return cerr.IdempotencyConflict(fmt.Errorf("policy id already used"))
					}

					out = existing
					return nil
				}

				if !cerr.IsCode(e, cerr.CodeResourceNotFound) {
					return e
				}

				out = model.ManagedPolicy{ID: in.ID, Family: in.Family, Code: in.Code, Name: in.Name, CreatedBy: actor, CreatedAt: uc.clock.Now()}
				return q.InsertPolicy(ctx, out)
			},
		)
	})
	return
}

type VersionInput struct {
	CommandID        uuid.UUID       `json:"command_id,omitempty"`
	ID               uuid.UUID       `json:"id"`
	Version          int             `json:"version"`
	Configuration    json.RawMessage `json:"configuration"`
	Conditions       json.RawMessage `json:"conditions"`
	ExpectedRevision int             `json:"expected_revision,omitempty"`
}

// Validate checks both the family-specific schema and bounded predicate tree.
func (uc *UseCase) Validate(family string, configuration, conditions json.RawMessage) (*condition.Expression, error) {
	f, ok := uc.registry.Family(family)
	if !ok {
		return nil, cerr.InvalidArgument(fmt.Errorf("unknown policy family"))
	}

	if len(configuration) == 0 || len(configuration) > 32768 || len(conditions) > 32768 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid policy document size"))
	}

	if err := f.Validate(configuration); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	var expr *condition.Expression
	if len(conditions) > 0 {
		d := json.NewDecoder(bytes.NewReader(conditions))
		d.DisallowUnknownFields()
		if err := d.Decode(&expr); err != nil {
			return nil, cerr.InvalidArgument(err)
		}

		if d.Decode(new(any)) != io.EOF {
			return nil, cerr.InvalidArgument(fmt.Errorf("trailing condition data"))
		}
	}

	if _, err := dynamicpolicy.CompileConditions(f, configuration, expr); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	return expr, nil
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
func (uc *UseCase) CreateVersion(ctx context.Context, policyID uuid.UUID, in VersionInput, actor uuid.UUID) (out model.ManagedPolicyVersion, err error) {
	p, err := uc.policy(ctx, policyID)
	if err != nil {
		return out, err
	}

	f, _ := uc.registry.Family(p.Family)
	if in.ID == uuid.Nil || actor == uuid.Nil || in.Version < 1 || in.Version > 2147483647 {
		return out, cerr.InvalidArgument(fmt.Errorf("invalid version identity"))
	}

	in.Conditions = normalizeConditions(in.Conditions)
	if _, err = uc.Validate(p.Family, in.Configuration, in.Conditions); err != nil {
		return out, err
	}

	err = uc.tx(ctx, p.Family, func(ctx context.Context, _ repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"create_version",
			in.ID,
			actor,
			policyID,
			in,
			&out,
			func() error {
				existing, e := q.GetVersion(ctx, in.ID)
				if e == nil {
					if existing.PolicyID != p.ID || existing.Version != in.Version || existing.CreatedBy != actor ||
						canonical(existing.Configuration) != canonical(in.Configuration) || canonical(existing.Conditions) != canonical(in.Conditions) {
						return cerr.IdempotencyConflict(fmt.Errorf("policy version id already used"))
					}

					out = existing
					return nil
				}

				if !cerr.IsCode(e, cerr.CodeResourceNotFound) {
					return e
				}

				now := uc.clock.Now().UTC().Truncate(time.Microsecond)
				out = model.ManagedPolicyVersion{
					ID:               in.ID,
					PolicyID:         p.ID,
					Version:          in.Version,
					Revision:         1,
					SchemaVersion:    f.SchemaVersion,
					EvaluatorVersion: f.EvaluatorVersion,
					Configuration:    in.Configuration,
					Conditions:       in.Conditions,
					CreatedBy:        actor,
					CreatedAt:        now,
					UpdatedAt:        now,
					UpdatedBy:        actor,
				}
				return q.InsertVersion(ctx, out)
			},
		)
	})
	return
}
func (uc *UseCase) EditDraft(ctx context.Context, policyID, versionID uuid.UUID, in VersionInput, actor uuid.UUID) (out model.ManagedPolicyVersion, err error) {
	p, err := uc.policy(ctx, policyID)
	if err != nil {
		return out, err
	}

	in.Conditions = normalizeConditions(in.Conditions)
	if in.CommandID == uuid.Nil || in.ExpectedRevision < 1 || actor == uuid.Nil {
		return out, cerr.InvalidArgument(fmt.Errorf("expected_revision required"))
	}

	if _, err = uc.Validate(p.Family, in.Configuration, in.Conditions); err != nil {
		return out, err
	}

	err = uc.tx(ctx, p.Family, func(ctx context.Context, _ repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"edit_draft",
			in.CommandID,
			actor,
			versionID,
			struct {
				PolicyID uuid.UUID
				Input    VersionInput
			}{policyID, in},
			&out,
			func() error {
				v, e := q.GetVersion(ctx, versionID)
				if e != nil {
					return e
				}

				if v.PolicyID != p.ID {
					return cerr.ResourceNotFound(fmt.Errorf("version not in policy"))
				}

				if v.PublishedAt != nil {
					return cerr.Conflict(fmt.Errorf("published version immutable"))
				}

				f, ok := uc.registry.Family(p.Family)
				if !ok || v.SchemaVersion != f.SchemaVersion || v.EvaluatorVersion != f.EvaluatorVersion {
					return cerr.Conflict(fmt.Errorf("draft schema/evaluator unsupported"))
				}

				if v.Revision != in.ExpectedRevision {
					return cerr.Conflict(fmt.Errorf("draft revision changed"))
				}

				v.Configuration = in.Configuration
				v.Conditions = in.Conditions
				v.UpdatedAt = uc.clock.Now()
				v.UpdatedBy = actor
				if e = q.UpdateDraft(ctx, v, in.ExpectedRevision); e != nil {
					return e
				}

				out, e = q.GetVersion(ctx, versionID)
				return e
			},
		)
	})
	return
}

type PublishInput struct {
	CommandID        uuid.UUID `json:"command_id,omitempty"`
	ExpectedRevision int       `json:"expected_revision"`
	Reason           string    `json:"reason"`
}

func validReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 512 }

// Publish records an immutable version after the checker approves the draft.
func (uc *UseCase) Publish(ctx context.Context, policyID, versionID uuid.UUID, in PublishInput, actor uuid.UUID) (out model.ManagedPolicyVersion, err error) {
	p, err := uc.policy(ctx, policyID)
	if err != nil {
		return out, err
	}

	if in.CommandID == uuid.Nil || in.ExpectedRevision < 1 || actor == uuid.Nil || !validReason(in.Reason) {
		return out, cerr.InvalidArgument(fmt.Errorf("revision, actor and reason required"))
	}

	err = uc.tx(ctx, p.Family, func(ctx context.Context, t repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"publish",
			in.CommandID,
			actor,
			versionID,
			struct {
				PolicyID uuid.UUID
				Input    PublishInput
			}{policyID, in},
			&out,
			func() error {
				v, e := q.GetVersion(ctx, versionID)
				if e != nil {
					return e
				}

				if v.PolicyID != p.ID {
					return cerr.ResourceNotFound(fmt.Errorf("version not in policy"))
				}

				if v.PublishedAt != nil {
					return cerr.Conflict(fmt.Errorf("version already published"))
				}

				if v.Revision != in.ExpectedRevision {
					return cerr.Conflict(fmt.Errorf("draft revision changed"))
				}

				f, ok := uc.registry.Family(p.Family)
				if !ok || v.SchemaVersion != f.SchemaVersion || v.EvaluatorVersion != f.EvaluatorVersion {
					return cerr.Conflict(fmt.Errorf("draft schema/evaluator unsupported"))
				}

				edited, e := q.HasDraftEditor(ctx, v.ID, actor)
				if e != nil {
					return e
				}

				if v.CreatedBy == actor || v.UpdatedBy == actor || edited {
					return cerr.Forbidden(fmt.Errorf("publisher must differ from draft creator and all editors"))
				}

				if _, e = uc.Validate(p.Family, v.Configuration, v.Conditions); e != nil {
					return e
				}

				now := uc.clock.Now().UTC().Truncate(time.Microsecond)
				if e = q.Publish(ctx, v.ID, in.ExpectedRevision, actor, now); e != nil {
					return e
				}

				if e = uc.record(
					ctx,
					t,
					q,
					model.PolicyVersionDecisionTargetType,
					v.ID,
					p.ID.String(),
					strconv.Itoa(v.Version),
					actor,
					"POLICY_VERSION_PUBLISHED",
					in.Reason,
					map[string]any{"family": p.Family, "schema_version": v.SchemaVersion, "evaluator_version": v.EvaluatorVersion},
					now,
				); e != nil {
					return e
				}

				out, e = q.GetVersion(ctx, v.ID)
				return e
			},
		)
	})
	return
}

type AssignmentInput struct {
	Scope      string     `json:"scope,omitempty"`
	SubjectID  string     `json:"subject_id,omitempty"`
	ID         uuid.UUID  `json:"id"`
	VersionID  uuid.UUID  `json:"version_id"`
	Priority   int        `json:"priority"`
	ValidFrom  time.Time  `json:"valid_from"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Reason     string     `json:"reason"`
}

// Activate creates a new effective interval for an admitted family scope.
func (uc *UseCase) Activate(ctx context.Context, in AssignmentInput, actor uuid.UUID) (out model.ManagedPolicyAssignment, err error) {
	if in.Scope == "" {
		in.Scope = "global"
		in.SubjectID = "*"
	}

	if in.ID == uuid.Nil || in.VersionID == uuid.Nil || actor == uuid.Nil || in.Priority < -100000 || in.Priority > 100000 ||
		in.ValidFrom.IsZero() || in.ValidUntil != nil && !in.ValidUntil.After(in.ValidFrom) || !validReason(in.Reason) {
		return out, cerr.InvalidArgument(fmt.Errorf("invalid assignment"))
	}

	var v model.ManagedPolicyVersion
	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		v, err = r.GetVersion(ctx, in.VersionID)
		return err
	})
	if err != nil {
		return out, err
	}

	p, err := uc.policy(ctx, v.PolicyID)
	if err != nil {
		return out, err
	}

	err = uc.tx(ctx, p.Family, func(ctx context.Context, t repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"activate",
			in.ID,
			actor,
			in.VersionID,
			in,
			&out,
			func() error {
				existing, e := q.GetAssignment(ctx, in.ID)
				if e == nil {
					if existing.Scope != in.Scope || existing.SubjectID != in.SubjectID || existing.VersionID != in.VersionID || existing.Priority != in.Priority ||
						!existing.ValidFrom.Equal(in.ValidFrom) || existing.Reason != in.Reason || (existing.ValidUntil == nil) != (in.ValidUntil == nil) ||
						(existing.ValidUntil != nil && !existing.ValidUntil.Equal(*in.ValidUntil)) || existing.CreatedBy != actor.String() {
						return cerr.IdempotencyConflict(fmt.Errorf("assignment id already used"))
					}

					out = existing
					return nil
				}

				if !cerr.IsCode(e, cerr.CodeResourceNotFound) {
					return e
				}

				v, e = q.GetVersion(ctx, in.VersionID)
				if e != nil {
					return e
				}

				if v.PublishedAt == nil {
					return cerr.Conflict(fmt.Errorf("publish policy before activation"))
				}

				f, ok := uc.registry.Family(p.Family)
				if !ok || v.SchemaVersion != f.SchemaVersion || v.EvaluatorVersion != f.EvaluatorVersion {
					return cerr.Conflict(fmt.Errorf("published schema/evaluator unsupported"))
				}

				if _, e = uc.Validate(p.Family, v.Configuration, v.Conditions); e != nil {
					return e
				}

				now := uc.clock.Now().UTC().Truncate(time.Microsecond)
				// Match the database's microsecond resolution before testing the interval.
				var until *time.Time
				if in.ValidUntil != nil {
					end := in.ValidUntil.UTC().Truncate(time.Microsecond)
					if !end.After(now) {
						return cerr.InvalidArgument(fmt.Errorf("assignment already expired"))
					}

					until = &end
				}

				// Allow immediate activation with a client timestamp, but not backdating
				// historical business conditions. A five-second clock/transport tolerance
				// is normalized to the authoritative instant.
				from := in.ValidFrom.UTC().Truncate(time.Microsecond)
				if from.Before(now) {
					if now.Sub(from) > 5*time.Second {
						return cerr.InvalidArgument(fmt.Errorf("cannot backdate assignment"))
					}

					from = now
				}

				if until != nil && !until.After(from) {
					return cerr.InvalidArgument(fmt.Errorf("empty interval"))
				}

				allowed := false
				for _, scope := range f.Scopes {
					if scope == in.Scope {
						allowed = true
						break
					}
				}

				if !allowed {
					return cerr.InvalidArgument(fmt.Errorf("scope unsupported for family"))
				}

				if in.Scope == "global" && in.SubjectID != "*" {
					return cerr.InvalidArgument(fmt.Errorf("global subject must be *"))
				}

				if in.Scope == "credit_owner" || in.Scope == "merchant_profile" || in.Scope == dynamicpolicy.AcceptancePointScope {
					parsed, e := uuid.Parse(in.SubjectID)
					if e != nil || parsed == uuid.Nil || parsed.String() != in.SubjectID {
						return cerr.InvalidArgument(fmt.Errorf("canonical internal subject UUID required"))
					}
				}

				exists, e := q.ScopeExists(ctx, in.Scope, in.SubjectID)
				if e != nil {
					return e
				}

				if !exists {
					return cerr.ResourceNotFound(fmt.Errorf("policy subject not found"))
				}

				out = model.ManagedPolicyAssignment{
					ID: in.ID, VersionID: v.ID, Family: p.Family, PolicyID: p.ID.String(), PolicyVersion: strconv.Itoa(v.Version), Scope: in.Scope, SubjectID: in.SubjectID,
					Priority: in.Priority, Reason: in.Reason, ValidFrom: from, ValidUntil: until,
					CreatedBy: actor.String(), CreatedAt: now, UpdatedAt: now,
				}
				if e = enforcePartitionCapacity(
					ctx,
					q,
					out,
					now,
					1,
				); e != nil {
					return e
				}

				if e = enforcePriorityConflict(ctx, q, f, out); e != nil {
					return e
				}

				if e = q.InsertAssignment(ctx, out); e != nil {
					return e
				}

				return uc.record(
					ctx,
					t,
					q,
					model.PolicyAssignmentDecisionTargetType,
					out.ID,
					out.PolicyID,
					out.PolicyVersion,
					actor,
					"POLICY_ASSIGNMENT_ACTIVATED",
					in.Reason,
					map[string]any{
						"scope":       out.Scope,
						"subject_id":  out.SubjectID,
						"priority":    out.Priority,
						"valid_from":  out.ValidFrom,
						"valid_until": out.ValidUntil,
					},
					now,
				)
			},
		)
	})
	return
}

type ExpireInput struct {
	CommandID  uuid.UUID `json:"command_id,omitempty"`
	ValidUntil time.Time `json:"valid_until"`
	Reason     string    `json:"reason"`
}

func (uc *UseCase) Expire(ctx context.Context, id uuid.UUID, in ExpireInput, actor uuid.UUID) (out model.ManagedPolicyAssignment, err error) {
	if in.CommandID == uuid.Nil || in.ValidUntil.IsZero() || actor == uuid.Nil || !validReason(in.Reason) {
		return out, cerr.InvalidArgument(fmt.Errorf("expiration and reason required"))
	}

	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.GetAssignment(ctx, id)
		return err
	})
	if err != nil {
		return out, err
	}

	family := out.Family
	err = uc.tx(ctx, family, func(ctx context.Context, t repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"expire",
			in.CommandID,
			actor,
			id,
			in,
			&out,
			func() error {
				a, e := q.GetAssignment(ctx, id)
				if e != nil {
					return e
				}

				now := uc.clock.Now().UTC().Truncate(time.Microsecond)
				until := in.ValidUntil.UTC().Truncate(time.Microsecond)
				if until.Before(now) && now.Sub(until) <= 5*time.Second {
					until = now
				}

				if until.Before(a.ValidFrom) && !now.After(a.ValidFrom) {
					until = a.ValidFrom
				}

				if until.Before(now) || until.Before(a.ValidFrom) || a.ValidUntil != nil && !until.Before(*a.ValidUntil) {
					return cerr.Conflict(fmt.Errorf("expiration can only shorten an effective interval"))
				}

				if e = q.CloseAssignment(ctx, id, until, now); e != nil {
					return e
				}

				if e = uc.record(
					ctx,
					t,
					q,
					model.PolicyAssignmentDecisionTargetType,
					a.ID,
					a.PolicyID,
					a.PolicyVersion,
					actor,
					"POLICY_ASSIGNMENT_EXPIRED",
					in.Reason,
					map[string]any{"valid_until": until},
					now,
				); e != nil {
					return e
				}

				out, e = q.GetAssignment(ctx, id)
				return e
			},
		)
	})
	return
}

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

// ListPolicies returns a bounded page in stable UUID order.
func (uc *UseCase) ListPolicies(ctx context.Context, after uuid.UUID, limit int) (out []model.ManagedPolicy, err error) {
	if limit < 1 || limit > 100 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid limit"))
	}

	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.ListPolicies(ctx, after, limit)
		return err
	})
	return
}
func (uc *UseCase) GetPolicy(ctx context.Context, id uuid.UUID) (model.ManagedPolicy, error) {
	return uc.policy(ctx, id)
}
func (uc *UseCase) ListVersions(ctx context.Context, id uuid.UUID, after, limit int) (out []model.ManagedPolicyVersion, err error) {
	if after < 0 || limit < 1 || limit > 100 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid version page"))
	}

	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.ListVersions(ctx, id, after, limit)
		return err
	})
	return
}
func (uc *UseCase) GetVersion(ctx context.Context, policyID, id uuid.UUID) (out model.ManagedPolicyVersion, err error) {
	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.GetVersion(ctx, id)
		if err == nil && out.PolicyID != policyID {
			return cerr.ResourceNotFound(fmt.Errorf("version not in policy"))
		}

		return err
	})
	return
}

// ListAssignments lists assignments in stable order after the requested cursor.
func (uc *UseCase) ListAssignments(ctx context.Context, after uuid.UUID, limit int) (out []model.ManagedPolicyAssignment, err error) {
	if limit < 1 || limit > 100 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid limit"))
	}

	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.ListAssignments(ctx, after, limit)
		return err
	})
	return
}

// ValidateInput supports the UI's dry validation without persisting a draft.
type ValidateInput struct {
	Configuration json.RawMessage `json:"configuration"`
	Conditions    json.RawMessage `json:"conditions"`
}
