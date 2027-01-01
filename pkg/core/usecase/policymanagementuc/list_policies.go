package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
