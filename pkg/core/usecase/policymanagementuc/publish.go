package policymanagementuc

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type PublishInput struct {
	CommandID        uuid.UUID `json:"command_id,omitempty"`
	ExpectedRevision int       `json:"expected_revision"`
	Reason           string    `json:"reason"`
}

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
