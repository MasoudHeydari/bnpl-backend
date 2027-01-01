package merchantsettlementuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestPointOriginationQuoteEvidenceKeepsExactFinancialFamilies(t *testing.T) {
	commission := settlementFixtureEvidence(merchantcommission.FamilyCode, policy.Ref{ID: "commission", Version: "1"})
	settlement := settlementFixtureEvidence(merchantsettlement.FamilyCode, policy.Ref{ID: "settlement", Version: "2"})
	limits := settlementFixtureEvidence(merchantprovisioningv1.FamilyCode, policy.Ref{ID: "provisioning", Version: "3"})
	want, err := policymanagementuc.MarshalSelectionEvidence(commission, settlement)
	require.NoError(t, err)

	got, err := pointOriginationQuoteEvidence([]policymanagementuc.EvidenceInput{limits, settlement, commission})
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(got))

	for _, input := range [][]policymanagementuc.EvidenceInput{
		{limits, commission}, {limits, settlement}, {commission, commission, settlement}, {commission, settlement, settlement},
	} {
		got, err := pointOriginationQuoteEvidence(input)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		require.Empty(t, got)
	}
}
