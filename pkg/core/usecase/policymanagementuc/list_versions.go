package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
