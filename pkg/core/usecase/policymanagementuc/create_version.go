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
