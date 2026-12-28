package policymanagementuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
