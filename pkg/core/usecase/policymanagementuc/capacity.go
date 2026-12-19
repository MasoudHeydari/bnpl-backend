package policymanagementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// enforcePartitionCapacity rejects activations that would push one
// Family/Scope/Subject partition past MaxCandidatesPerPartition. The count
// includes every future interval the runtime loads, not only overlaps with the
// proposed assignment. Call under the exclusive family fence in the insert TX.
func enforcePartitionCapacity(
	ctx context.Context,
	q repo.ManagedPolicyTx,
	assignment model.ManagedPolicyAssignment,
	at time.Time,
	additions int,
) error {
	count, err := q.CountRuntimeCandidates(
		ctx,
		assignment.Family,
		assignment.Scope,
		assignment.SubjectID,
		at,
	)
	if err != nil {
		return err
	}

	if count+additions > dynamicpolicy.MaxCandidatesPerPartition {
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
