//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_OnboardingWizardRecognizesPublishedPointLink(t *testing.T) {
	fx := activatePublishedPointLinkFixture(t)
	actor := localFakeProviderActor(
		permission.MerchantParticipationsReadMerchant,
		permission.AgreementsReadMerchant,
		permission.MerchantPaymentLinksManageMerchant,
	)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	const path = "/api/v1/merchant/onboarding/status"
	type wizardState struct {
		Data struct {
			CurrentStage               string   `json:"current_stage"`
			CompletedStages            []string `json:"completed_stages"`
			CanIssuePaymentLink        bool     `json:"can_issue_payment_link"`
			CanIssuePreviewPaymentLink bool     `json:"can_issue_preview_payment_link"`
			PurchaseAvailable          bool     `json:"purchase_available"`
			NewCommitmentAllowed       bool     `json:"new_commitment_allowed"`
			Readiness                  struct {
				SettlementReadiness string `json:"settlement_readiness"`
				OperationalReady    bool   `json:"operational_ready"`
			} `json:"readiness"`
			Points []struct {
				ID           model.MerchantAcceptancePointID `json:"id"`
				PaymentLinks struct {
					PublishedCount       int `json:"published_count"`
					UsablePublishedCount int `json:"usable_published_count"`
				} `json:"payment_links"`
			} `json:"acceptance_points"`
		} `json:"data"`
	}
	readAs := func(owner model.ExternalMerchantID, reader permission.AuthContext) wizardState {
		t.Helper()
		response := fx.getJSON(t, path, onboardingWorkspaceHeaders(reader, owner, scope), http.StatusOK)
		require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
		require.NotContains(t, response.Body.String(), fx.publicToken)
		require.NotContains(t, response.Body.String(), "settlement_destination")
		var state wizardState
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &state))
		return state
	}
	read := func(owner model.ExternalMerchantID) wizardState { return readAs(owner, actor) }
	published := read(fx.merchant)
	require.Equal(t, "onboarding_complete", published.Data.CurrentStage)
	require.Contains(t, published.Data.CompletedStages, "payment_link_published")
	require.Len(t, published.Data.Points, 1)
	require.Equal(t, fx.point, published.Data.Points[0].ID)
	require.Equal(t, 1, published.Data.Points[0].PaymentLinks.PublishedCount)
	require.Equal(t, 1, published.Data.Points[0].PaymentLinks.UsablePublishedCount)
	require.True(t, published.Data.CanIssuePaymentLink)
	require.False(t, published.Data.CanIssuePreviewPaymentLink)
	require.Equal(t, "ready", published.Data.Readiness.SettlementReadiness)
	require.True(t, published.Data.Readiness.OperationalReady)
	require.True(t, published.Data.PurchaseAvailable)
	require.True(t, published.Data.NewCommitmentAllowed)

	readOnly := readAs(fx.merchant, localFakeProviderActor(permission.MerchantParticipationsReadMerchant))
	require.False(t, readOnly.Data.CanIssuePaymentLink)
	require.True(t, readOnly.Data.PurchaseAvailable, "viewing permission cannot change Point readiness")

	fx.postJSON(
		t,
		"/merchant/payment-links/"+fx.linkID.String()+"/rotate",
		withNewCommand(fx.manageHeaders),
		map[string]any{"grace_period_seconds": 1800},
		http.StatusCreated,
	)
	rotated := read(fx.merchant)
	require.Equal(t, "onboarding_complete", rotated.Data.CurrentStage)
	require.Equal(t, 1, rotated.Data.Points[0].PaymentLinks.PublishedCount, "rotation versions share one logical link root")
	require.Equal(t, 1, rotated.Data.Points[0].PaymentLinks.UsablePublishedCount)

	fx.postJSON(t, "/merchant/payment-links/"+fx.linkID.String()+"/revoke", fx.manageHeaders, nil, http.StatusOK)
	revoked := read(fx.merchant)
	require.Equal(t, "onboarding_complete", revoked.Data.CurrentStage)
	require.Contains(t, revoked.Data.CompletedStages, "payment_link_published")
	require.Len(t, revoked.Data.Points, 1)
	require.Equal(t, 1, revoked.Data.Points[0].PaymentLinks.PublishedCount)
	require.Zero(t, revoked.Data.Points[0].PaymentLinks.UsablePublishedCount)
	require.True(t, revoked.Data.CanIssuePaymentLink, "revoking a link does not revoke Point authority")
	require.False(t, revoked.Data.PurchaseAvailable)
	require.False(t, revoked.Data.NewCommitmentAllowed)

	fx.postJSON(
		t,
		"/merchant/payment-links",
		withNewCommand(fx.manageHeaders),
		map[string]any{"acceptance_point_id": fx.point, "expected_activation_revision": fx.revision, "financing_plan_id": fx.plan, "financing_plan_version_id": fx.planVersion},
		http.StatusCreated,
	)
	reissued := read(fx.merchant)
	require.Equal(t, "onboarding_complete", reissued.Data.CurrentStage)
	require.Equal(t, 2, reissued.Data.Points[0].PaymentLinks.PublishedCount)
	require.Equal(t, 1, reissued.Data.Points[0].PaymentLinks.UsablePublishedCount)
	require.True(t, reissued.Data.PurchaseAvailable)

	foreign := read(model.ExternalMerchantID(uuid.New()))
	require.Equal(t, "open_draft", foreign.Data.CurrentStage)
	require.Empty(t, foreign.Data.Points)
}
