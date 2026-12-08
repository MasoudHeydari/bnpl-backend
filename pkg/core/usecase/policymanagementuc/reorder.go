package policymanagementuc

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReorderInput replaces multiple effective intervals at one instant. The
// caller supplies new identities so historical assignments are never edited.
// Every reordered assignment must belong to the same family, scope and subject
// as the input; priorities are only comparable within one such partition.
type ReorderInput struct {
	CommandID uuid.UUID `json:"command_id"`
	Family    string    `json:"family"`
	// Scope defaults to "global" when empty.
	Scope string `json:"scope,omitempty"`
	// SubjectID defaults to "*" for the global scope.
	SubjectID string        `json:"subject_id,omitempty"`
	Reason    string        `json:"reason"`
	Items     []ReorderItem `json:"items"`
}

type ReorderItem struct {
	AssignmentID  uuid.UUID `json:"assignment_id"`
	ReplacementID uuid.UUID `json:"replacement_id"`
	Priority      int       `json:"priority"`
}

// Reorder closes all selected intervals before checking new priorities. This
// permits swapping two priorities without a transient conflict or a partial
// change. Any conflict (including a scheduled assignment) rolls back all rows.
func (uc *UseCase) Reorder(ctx context.Context, in ReorderInput, actor uuid.UUID) (out []model.ManagedPolicyAssignment, err error) {
	if in.Scope == "" {
		in.Scope = "global"
	}

	if in.Scope == "global" && in.SubjectID == "" {
		in.SubjectID = "*"
	}

	if actor == uuid.Nil || in.CommandID == uuid.Nil || !validReason(in.Reason) || len(in.Items) < 1 || len(in.Items) > 100 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid reorder request"))
	}

	family, ok := uc.registry.Family(in.Family)
	if !ok {
		return nil, cerr.InvalidArgument(fmt.Errorf("unknown family"))
	}

	if !slices.Contains(family.Scopes, in.Scope) || in.SubjectID == "" || in.Scope == "global" && in.SubjectID != "*" {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid reorder scope or subject"))
	}

	ids := make(map[uuid.UUID]bool, len(in.Items)*2)
	for _, item := range in.Items {
		if item.AssignmentID == uuid.Nil || item.ReplacementID == uuid.Nil || item.AssignmentID == item.ReplacementID || ids[item.AssignmentID] || ids[item.ReplacementID] || item.Priority < -100000 || item.Priority > 100000 {
			return nil, cerr.InvalidArgument(fmt.Errorf("invalid or duplicate reorder item"))
		}

		ids[item.AssignmentID] = true
		ids[item.ReplacementID] = true
	}

	err = uc.tx(ctx, in.Family, func(ctx context.Context, t repo.Tx, q repo.ManagedPolicyTx) error {
		return withReceipt(
			ctx,
			q,
			"reorder",
			in.CommandID,
			actor,
			uuid.Nil,
			in,
			&out,
			func() error {
				now := uc.clock.Now().UTC().Truncate(time.Microsecond)
				old := make([]model.ManagedPolicyAssignment, 0, len(in.Items))
				for _, item := range in.Items {
					a, e := q.GetAssignment(ctx, item.AssignmentID)
					if e != nil {
						return e
					}

					if a.Family != in.Family || a.Scope != in.Scope || a.SubjectID != in.SubjectID {
						return cerr.Conflict(fmt.Errorf("assignment %s is outside the reorder family, scope or subject", a.ID))
					}

					if now.Before(a.ValidFrom) || a.ValidUntil != nil && !now.Before(*a.ValidUntil) || a.Priority == item.Priority {
						return cerr.Conflict(fmt.Errorf("assignment is not effective or priority is unchanged"))
					}

					old = append(old, a)
				}

				for _, a := range old {
					if e := q.CloseAssignment(ctx, a.ID, now, now); e != nil {
						return e
					}
				}

				// All replacements are nonempty and in one partition. Count once,
				// after the closes, so closed historical rows do not consume slots.
				if e := enforcePartitionCapacity(
					ctx,
					q,
					old[0],
					now,
					len(old),
				); e != nil {
					return e
				}

				out = make([]model.ManagedPolicyAssignment, 0, len(old))
				for i, a := range old {
					item := in.Items[i]
					next := a
					next.ID = item.ReplacementID
					next.Priority = item.Priority
					next.ValidFrom = now
					next.Reason = in.Reason
					next.CreatedAt = now
					next.UpdatedAt = now
					next.CreatedBy = actor.String()
					if e := enforcePriorityConflict(ctx, q, family, next); e != nil {
						return e
					}

					if e := q.InsertAssignment(ctx, next); e != nil {
						return e
					}

					if e := uc.record(
						ctx,
						t,
						q,
						model.PolicyAssignmentDecisionTargetType,
						next.ID,
						next.PolicyID,
						next.PolicyVersion,
						actor,
						"POLICY_ASSIGNMENT_REORDERED",
						in.Reason,
						map[string]any{
							"previous_assignment_id": a.ID,
							"previous_priority":      a.Priority,
							"priority":               next.Priority,
							"command_id":             in.CommandID,
						},
						now,
					); e != nil {
						return e
					}

					out = append(out, next)
				}

				return nil
			},
		)
	})
	return
}
