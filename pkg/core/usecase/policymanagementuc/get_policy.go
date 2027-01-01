package policymanagementuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (uc *UseCase) GetPolicy(ctx context.Context, id uuid.UUID) (model.ManagedPolicy, error) {
	return uc.policy(ctx, id)
}
