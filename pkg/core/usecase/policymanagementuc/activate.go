package policymanagementuc

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
