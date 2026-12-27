package merchantparticipationrs

import (
	"encoding/json"
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/stretchr/testify/require"
)

func TestWizardResponseProjectionPreservesWire(t *testing.T) {
	sample := merchantparticipationuc.OnboardingWizardStatus{
		CompletedStages: []string{},
		Points:          []merchantparticipationuc.OnboardingWizardPoint{{Eligibility: []repo.OnboardingWizardEligibility{}, Annexes: []merchantparticipationuc.OnboardingWizardDocument{}, PaymentLinks: repo.OnboardingWizardPaymentLinks{PreparedCount: 2, PublishedCount: 1}}},
		NextActions:     []string{"issue_link"}, CanIssuePreviewPaymentLink: true,
	}
	for _, old := range []merchantparticipationuc.OnboardingWizardStatus{{}, sample} {
		before, err := json.Marshal(old)
		require.NoError(t, err)
		after, err := json.Marshal(toOnboardingWizardStatusResponse(old))
		require.NoError(t, err)
		require.JSONEq(t, string(before), string(after))
	}
	status := merchantparticipationuc.StatusOutput{FinancingEligibility: []merchantparticipationuc.FinancingSummary{}, Blockers: []merchantparticipationuc.StatusBlocker{{Code: "test"}}}
	before, err := json.Marshal(status)
	require.NoError(t, err)
	after, err := json.Marshal(toStatusOutputResponse(status))
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))
}
