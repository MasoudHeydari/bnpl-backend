package merchantparticipationrs

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"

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

func TestWizardTransportUUIDAndReadinessGolden(t *testing.T) {
	id := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	master := model.AgreementID(uuid.MustParse("00000000-0000-0000-0000-000000000002"))
	plan := model.FinancingPlanVersionID(uuid.MustParse("00000000-0000-0000-0000-000000000003"))
	document := merchantparticipationuc.OnboardingWizardDocument{ID: model.AgreementID(id), TemplateID: model.AgreementTemplateID(id), TemplateVersion: 1, MasterID: &master, PlanVersionID: &plan}
	golden := `{"id":"00000000-0000-0000-0000-000000000001","status":"","template_id":"00000000-0000-0000-0000-000000000001","template_version":1,"acknowledged":false,"effective":false,"master_id":"00000000-0000-0000-0000-000000000002","plan_version_id":"00000000-0000-0000-0000-000000000003"}`
	for _, v := range []any{document, toOnboardingWizardDocumentResponse(document)} {
		encoded, err := json.Marshal(v)
		require.NoError(t, err)
		require.Equal(t, golden, string(encoded))
	}
	wizard := merchantparticipationuc.OnboardingWizardStatus{AgreementDocumentsAccess: "restricted", Readiness: merchantparticipationuc.OnboardingWizardReadiness{CommercialTerms: "snapshot_available", PublicationCommercial: "blocked", SettlementReadiness: "destination_changed"}, Points: []merchantparticipationuc.OnboardingWizardPoint{{ID: model.MerchantAcceptancePointID(id), Channel: model.ExternalSalesChannelID("channel-1"), Annexes: []merchantparticipationuc.OnboardingWizardDocument{document}}}}
	before, err := json.Marshal(wizard)
	require.NoError(t, err)
	after, err := json.Marshal(toOnboardingWizardStatusResponse(wizard))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Contains(t, string(after), `"agreement_documents_access":"restricted"`)
	require.Contains(t, string(after), `"sales_channel_id":"channel-1"`)
	require.Contains(t, string(after), `"settlement_readiness":"destination_changed"`)
}
