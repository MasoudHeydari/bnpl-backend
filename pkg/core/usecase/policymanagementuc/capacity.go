package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// enforcePartitionCapacity rejects activations that would push one
// Family/Scope/Subject partition past MaxCandidatesPerPartition. The count
// includes future scheduled overlaps so runtime cannot be poisoned by deferred
// intervals. Call under the exclusive family fence in the same TX as insert.
func enforcePartitionCapacity(
	ctx context.Context,
	q repo.ManagedPolicyTx,
	_ dynamicpolicy.Family,
	assignment model.ManagedPolicyAssignment,
) error {
	count, err := q.CountOverlappingCandidates(ctx, assignment)
	if err != nil {
		return err
	}

	if count >= dynamicpolicy.MaxCandidatesPerPartition {
		return cerr.Conflict(fmt.Errorf(
			"policy candidate capacity exceeded for family %s scope %s (limit %d)",
			assignment.Family,
			assignment.Scope,
			dynamicpolicy.MaxCandidatesPerPartition,
		))
	}

	return nil
}

// enforcePriorityConflict rejects overlapping equal priorities inside one
// partition for exclusive compositions. collect_matches allows equal priorities.
func enforcePriorityConflict(
	ctx context.Context,
	q repo.ManagedPolicyTx,
	family dynamicpolicy.Family,
	assignment model.ManagedPolicyAssignment,
) error {
	if dynamicpolicy.NormalizeComposition(family.Composition) == dynamicpolicy.CompositionCollectMatches {
		return nil
	}

	conflict, err := q.HasPriorityConflict(ctx, assignment)
	if err != nil {
		return err
	}

	if conflict {
		return cerr.Conflict(fmt.Errorf("overlapping priority in scope"))
	}

	return nil
}
