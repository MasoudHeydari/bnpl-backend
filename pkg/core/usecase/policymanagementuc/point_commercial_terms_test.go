package policymanagementuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
)

func TestPointPolicyScopeDoesNotFallBack(t *testing.T) {
	id := model.MerchantAcceptancePointID{1}
	sibling := model.MerchantAcceptancePointID{2}
	require.True(t, isExactPointCandidate(id, dynamicpolicy.Candidate{Scope: dynamicpolicy.AcceptancePointScope, SubjectID: id.String()}))
	require.False(t, isExactPointCandidate(id, dynamicpolicy.Candidate{Scope: dynamicpolicy.AcceptancePointScope, SubjectID: sibling.String()}))
	require.False(t, isExactPointCandidate(id, dynamicpolicy.Candidate{Scope: "merchant_profile", SubjectID: id.String()}))
	require.False(t, isExactPointCandidate(id, dynamicpolicy.Candidate{Scope: "global", SubjectID: "*"}))
	for _, f := range []dynamicpolicy.Family{merchantcommission.Family(), merchantsettlement.Family()} {
		require.Equal(t, []string{dynamicpolicy.AcceptancePointScope, "merchant_profile", "global"}, f.ScopePrecedence)
	}
}
