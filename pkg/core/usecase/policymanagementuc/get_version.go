package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
