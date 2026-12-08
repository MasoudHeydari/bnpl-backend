package customercredituc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPriorCreditDenialOnlyReplaysForSameRuleRevision(t *testing.T) {
	t.Parallel()
	same := model.CreditAllocationRule{ID: model.CreditAllocationRuleID(uuid.New()), Version: 2}
	prior := model.Decision{Outcome: model.DeniedDecisionOutcome, PolicyID: same.ID.String(), PolicyVersion: "2"}
	require.True(t, sameDeniedAllocationRule(prior, same))
	changed := same
	changed.Version++
	require.False(t, sameDeniedAllocationRule(prior, changed))
	changed = same
	changed.ID = model.CreditAllocationRuleID(uuid.New())
	require.False(t, sameDeniedAllocationRule(prior, changed))
	prior.Outcome = model.ApprovedDecisionOutcome
	require.False(t, sameDeniedAllocationRule(prior, same))
}
