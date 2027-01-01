package policymanagementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
