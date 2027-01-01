package merchantparticipationrs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// renamedWizardJSON converts only the known public member names in the
// legacy comparison fixture; Core serialization remains untouched.
func renamedWizardJSON(raw []byte) string {
	return strings.NewReplacer(
		`"master_id":`, `"master_agreement_id":`,
		`"plan_id":`, `"financing_plan_id":`,
		`"plan_version_id":`, `"financing_plan_version_id":`,
		`"plan_code":`, `"financing_plan_code":`,
		`"eligibility":`, `"financing_plan_eligibilities":`,
		`"publication_commercial":`, `"commercial_publication_status":`,
		`"financing_eligibility":`, `"financing_plan_eligibilities":`,
		`"purchase_channel_eligibility":`, `"purchase_channel_eligibilities":`,
		`"channel":`, `"purchase_channel":`,
	).Replace(string(raw))
}

func TestWizardResponseProjectionPreservesWire(t *testing.T) {
	sample := merchantparticipationuc.OnboardingWizardStatus{
		CompletedStages:       []string{},
		PublicationReadyPlans: []model.PointActivationPlanSelection{{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}}},
		Points:                []merchantparticipationuc.OnboardingWizardPoint{{Eligibility: []repo.OnboardingWizardEligibility{}, Annexes: []merchantparticipationuc.OnboardingWizardDocument{}, PaymentLinks: repo.OnboardingWizardPaymentLinks{PreparedCount: 2, PublishedCount: 1}}},
		NextActions:           []string{"issue_link"}, CanIssuePreviewPaymentLink: true,
	}
	for _, old := range []merchantparticipationuc.OnboardingWizardStatus{{}, sample} {
		before, err := json.Marshal(old)
		require.NoError(t, err)
		after, err := json.Marshal(toOnboardingWizardStatusResponse(old))
		require.NoError(t, err)
		require.JSONEq(t, renamedWizardJSON(before), string(after))
	}
	status := merchantparticipationuc.StatusOutput{FinancingEligibility: []merchantparticipationuc.FinancingSummary{}, Blockers: []merchantparticipationuc.StatusBlocker{{Code: "test"}}}
	before, err := json.Marshal(status)
	require.NoError(t, err)
	after, err := json.Marshal(toStatusOutputResponse(status))
	require.NoError(t, err)
	require.JSONEq(t, renamedWizardJSON(before), string(after))
}

func TestWizardTransportUUIDAndReadinessGolden(t *testing.T) {
	id := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	master := model.AgreementID(uuid.MustParse("00000000-0000-0000-0000-000000000002"))
	plan := model.FinancingPlanVersionID(uuid.MustParse("00000000-0000-0000-0000-000000000003"))
	document := merchantparticipationuc.OnboardingWizardDocument{ID: model.AgreementID(id), TemplateID: model.AgreementTemplateID(id), TemplateVersion: 1, MasterID: &master, PlanVersionID: &plan}
	golden := `{"id":"00000000-0000-0000-0000-000000000001","status":"","template_id":"00000000-0000-0000-0000-000000000001","template_version":1,"acknowledged":false,"effective":false,"master_agreement_id":"00000000-0000-0000-0000-000000000002","financing_plan_version_id":"00000000-0000-0000-0000-000000000003"}`
	original, err := json.Marshal(document)
	require.NoError(t, err)
	require.Equal(t, golden, renamedWizardJSON(original))
	encoded, err := json.Marshal(toOnboardingWizardDocumentResponse(document))
	require.NoError(t, err)
	require.Equal(t, golden, string(encoded))
	wizard := merchantparticipationuc.OnboardingWizardStatus{AgreementDocumentsAccess: "restricted", Readiness: merchantparticipationuc.OnboardingWizardReadiness{CommercialTerms: "snapshot_available", PublicationCommercial: "blocked", SettlementReadiness: "destination_changed"}, Points: []merchantparticipationuc.OnboardingWizardPoint{{ID: model.MerchantAcceptancePointID(id), Channel: model.ExternalSalesChannelID("channel-1"), Annexes: []merchantparticipationuc.OnboardingWizardDocument{document}}}}
	before, err := json.Marshal(wizard)
	require.NoError(t, err)
	after, err := json.Marshal(toOnboardingWizardStatusResponse(wizard))
	require.NoError(t, err)
	require.Equal(t, renamedWizardJSON(before), string(after))
	require.Contains(t, string(after), `"agreement_documents_access":"restricted"`)
	require.Contains(t, string(after), `"sales_channel_id":"channel-1"`)
	require.Contains(t, string(after), `"settlement_readiness":"destination_changed"`)
}

func TestPointLifecycleTransportScopesAndRejectsSpoofedMerchant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	point := uuid.NewString()
	merchant := uuid.NewString()
	command := uuid.NewString()
	actor := permission.AuthContext{SubjectID: model.SubjectID{1}, TenantID: model.TenantID{2}, ContextID: model.ContextID{3}, Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code}}
	for _, tc := range []struct {
		name  string
		admin bool
		body  string
		valid bool
	}{
		{"merchant suspend", false, `{"expected_revision":0,"status":"suspended","reason":"own sale pause"}`, true},
		{"merchant cannot spoof owner", false, `{"expected_revision":0,"status":"suspended","reason":"pause","external_merchant_id":"` + merchant + `"}`, false},
		{"merchant cannot directly activate", false, `{"expected_revision":0,"status":"active","reason":"pause"}`, false},
		{"only one command document", false, `{"expected_revision":0,"status":"suspended","reason":"pause"}{}`, false},
		{"missing revision", false, `{"status":"suspended","reason":"pause"}`, false},
		{"admin exact scope", true, `{"external_merchant_id":"` + merchant + `","expected_revision":1,"status":"pending_readiness","reason":"hold resolved"}`, true},
		{"admin missing scope", true, `{"expected_revision":0,"status":"terminated","reason":"close"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rr)
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", command)
			c.Request = req.WithContext(permission.WithAuthContext(req.Context(), actor))
			c.Params = gin.Params{{Key: "acceptance_point_id", Value: point}}
			input, ok := toPointLifecycleInput(c, tc.admin)
			require.Equal(t, tc.valid, ok)
			if !tc.valid {
				require.GreaterOrEqual(t, rr.Code, 400)
				return
			}

			require.Equal(t, point, input.PointID.String())
			require.Equal(t, command, input.CommandID.String())
			require.Equal(t, actor, input.Auth)
			if tc.admin {
				require.Equal(t, merchant, input.AdminMerchant.String())
			} else {
				require.True(t, input.AdminMerchant.IsZero())
			}
		})
	}
}

func TestAdminOnboardingAuditNotInMerchantWizard(t *testing.T) {
	status := merchantparticipationuc.OnboardingWizardStatus{
		AdminReview: &model.OnboardingApplicationReview{DraftID: model.MerchantOnboardingDraftID{1}, Revision: 7, Reason: "private operator note", Actor: model.SubjectID{9}},
	}
	merchant, err := json.Marshal(toOnboardingWizardStatusResponse(status))
	require.NoError(t, err)
	require.NotContains(t, string(merchant), "private operator note")
	require.NotContains(t, string(merchant), "actor_subject_id")
	admin, err := json.Marshal(toAdminOnboardingDetailResponse(status))
	require.NoError(t, err)
	require.Contains(t, string(admin), "private operator note")
	require.Contains(t, string(admin), "actor_subject_id")
	require.Contains(t, string(admin), `"revision":7`)
}

func TestOnboardingPlanSelectionTransportAcceptsOnlyExactVersionIDs(t *testing.T) {
	draft := uuid.NewString()
	id := uuid.NewString()
	cmd := uuid.NewString()
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{"financing_plan_version_ids":["` + id + `"]}`, true},
		{`{"financing_plan_version_ids":[]}`, false},
		{`{"financing_plan_version_ids":["00000000-0000-0000-0000-000000000000"]}`, false},
		{`{"financing_plan_version_ids":["` + id + `"],"max_purchase_amount_minor":9999999}`, false},
		{`{"financing_plan_version_ids":["` + id + `"],"external_merchant_id":"` + uuid.NewString() + `"}`, false},
	} {
		rr := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rr)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.Header.Set("Idempotency-Key", cmd)
		c.Params = gin.Params{{Key: "application_id", Value: draft}}
		gotDraft, gotCommand, versions, ok := toOnboardingPlanSelectionInput(c)
		require.Equal(t, tc.valid, ok, tc.body)
		if ok {
			require.Equal(t, draft, gotDraft.String())
			require.Equal(t, cmd, gotCommand.String())
			require.Len(t, versions, 1)
			require.Equal(t, id, versions[0].String())
		} else {
			require.GreaterOrEqual(t, rr.Code, 400)
		}
	}
}

func TestOnboardingPlanOptionShowsCommercialTermsWithoutPolicyIdentifiers(t *testing.T) {
	in := merchantparticipationuc.OnboardingPlanOption{
		PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}, Code: "pay_in_4", Name: "Four installments",
		InstallmentCount: 4, InitialPaymentRequired: true, CommissionRateBPS: 400, CanSelect: true,
		SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
	}
	got := toOnboardingPlanOptionResponse(in)
	require.Equal(t, 4, got.InstallmentCount)
	require.True(t, got.InitialPaymentRequired)
	require.True(t, got.CanSelect)
	require.Equal(t, model.RateBPS(400), got.CommissionRateBPS)
	require.Len(t, got.SettlementSchedule, 1)
	require.Equal(t, 5, got.SettlementSchedule[0].DayOfMonth)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "policy_id")
	require.NotContains(t, string(raw), "assignment_id")
}

func TestWizardTransportPreservesCommercialTermsTriState(t *testing.T) {
	yes, no := true, false
	for _, v := range []*bool{&yes, &no, nil} {
		eligibility := repo.OnboardingWizardEligibility{TermsAvailable: v}
		document := merchantparticipationuc.OnboardingWizardDocument{TermsCurrent: v}
		for _, pair := range []struct{ core, wire any }{
			{eligibility, toOnboardingWizardEligibilityResponse(eligibility)},
			{document, toOnboardingWizardDocumentResponse(document)},
		} {
			expected, err := json.Marshal(pair.core)
			require.NoError(t, err)
			actual, err := json.Marshal(pair.wire)
			require.NoError(t, err)
			require.JSONEq(t, renamedWizardJSON(expected), string(actual))
		}
	}
}

func TestPointSuspensionReviewExplanationPreservesMerchantEvidence(t *testing.T) {
	const submitted = "درخواست بررسی; original evidence."
	review := model.PointSuspensionReview{Explanation: submitted}
	require.Equal(t, submitted, toPointSuspensionReviewResponse(review, false).Explanation)
	require.Equal(t, submitted, toPointSuspensionReviewResponse(review, true).Explanation)
}

func TestOnboardingApplicationQueryReferencesDraftIdentity(t *testing.T) {
	id := uuid.NewString()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/?application_id="+id, nil)
	got, ok := onboardingDraftIDQuery(c)
	require.True(t, ok)
	require.Equal(t, id, got.String())
}
