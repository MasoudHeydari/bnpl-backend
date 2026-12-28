package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
