package policymanagementuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
)

func TestPointPolicyScopeMatchesOnlyApplicableSubjects(t *testing.T) {
	point := model.MerchantAcceptancePoint{
		ID: model.MerchantAcceptancePointID{1}, MerchantProfileID: model.MerchantProfileID{2},
		SalesChannel: model.SalesChannelSnapshot{Kind: model.SocialMediaSalesChannel},
	}
	for _, tc := range []struct {
		scope, subject string
		allowed        bool
	}{
		{dynamicpolicy.AcceptancePointScope, point.ID.String(), true},
		{dynamicpolicy.AcceptancePointScope, (model.MerchantAcceptancePointID{3}).String(), false},
		{"merchant_profile", point.MerchantProfileID.String(), true},
		{"merchant_profile", (model.MerchantProfileID{4}).String(), false},
		{dynamicpolicy.SalesChannelTypeScope, "social_media", true},
		{dynamicpolicy.SalesChannelTypeScope, "website", false},
		{dynamicpolicy.SalesChannelTypeScope, point.SalesChannel.ID.String(), false},
		{"global", "*", true},
		{"global", point.ID.String(), false},
	} {
		t.Run(tc.scope+"/"+tc.subject, func(t *testing.T) {
			require.Equal(t, tc.allowed, pointCommercialCandidateMatches(point, dynamicpolicy.Candidate{Scope: tc.scope, SubjectID: tc.subject}))
		})
	}

	for _, f := range []dynamicpolicy.Family{merchantcommission.Family(), merchantsettlement.Family()} {
		require.Equal(t, []string{dynamicpolicy.AcceptancePointScope, "merchant_profile", dynamicpolicy.SalesChannelTypeScope, "global"}, f.ScopePrecedence)
	}
}
