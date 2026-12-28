package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListAssignments lists assignments in stable order after the requested cursor.
func (uc *UseCase) ListAssignments(ctx context.Context, after uuid.UUID, limit int) (out []model.ManagedPolicyAssignment, err error) {
	if limit < 1 || limit > 100 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid limit"))
	}

	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.ListAssignments(ctx, after, limit)
		return err
	})
	return
}
