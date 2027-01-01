package customercredituc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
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

func TestFixedLimitAssessmentEnforcesManagedCeiling(t *testing.T) {
	t.Parallel()

	selected, err := initialcreditlimit.NewConfigured(
		policy.Ref{ID: uuid.NewString(), Version: "1"},
		[]byte(`{"default_amount_minor":800,"max_amount_minor":1000,"valid_days":60}`),
	)
	require.NoError(t, err)

	uc := &UseCase{}
	now := time.Date(2026, time.July, 22, 12, 0, 0, 0, time.UTC)
	rule := model.CreditAllocationRule{
		Strategy:         model.FixedLimitCreditAllocationStrategy,
		Currency:         model.IRRCurrency,
		FixedAmountMinor: 1000,
	}
	atLimit, err := uc.fixedLimitAssessment(rule, selected, now)
	require.NoError(t, err)
	require.EqualValues(t, 1000, atLimit.AmountMinor)
	require.Equal(t, selected.Ref().ID, atLimit.PolicyID)
	require.Equal(t, selected.Ref().Version, atLimit.PolicyVersion)

	rule.FixedAmountMinor = 1001
	_, err = uc.fixedLimitAssessment(rule, selected, now)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}
