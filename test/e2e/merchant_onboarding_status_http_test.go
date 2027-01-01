//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_DevelopmentMerchantOnboardingStatusResumesFromServer(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	_ = fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, false)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	actor := localFakeProviderActor(
		permission.MerchantParticipationsSubmitMerchant,
		permission.MerchantParticipationsReadMerchant,
	)
	wide := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	limited := model.MerchantOutletScope{
		Kind:      model.SelectedMerchantOutlets,
		OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
	}
	headers := onboardingWorkspaceHeaders(actor, merchant, wide)
	const statusPath = "/api/v1/merchant/onboarding/status"
	const draftPath = "/merchant/onboarding/draft"

	get := func(h map[string]string, status int) *httptest.ResponseRecorder {
		return callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodGet, path: statusPath, headers: h, status: status,
		})
	}
	get(onboardingWorkspaceHeaders(actor, merchant, limited), http.StatusForbidden)
	noRead := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant)
	get(onboardingWorkspaceHeaders(noRead, merchant, wide), http.StatusForbidden)

	type wizardState struct {
		Data struct {
			CurrentStage               string          `json:"current_stage"`
			MerchantProfile            json.RawMessage `json:"merchant_profile"`
			Draft                      json.RawMessage `json:"draft"`
			CanIssuePaymentLink        *bool           `json:"can_issue_payment_link"`
			CanIssuePreviewPaymentLink *bool           `json:"can_issue_preview_payment_link"`
			PurchaseAvailable          *bool           `json:"purchase_available"`
			NewCommitmentAllowed       *bool           `json:"new_commitment_allowed"`
		} `json:"data"`
	}
	var empty wizardState
	initial := get(headers, http.StatusOK)
	require.Equal(t, "private, no-store", initial.Header().Get("Cache-Control"))
	client.decode(initial, &empty)
	require.Equal(t, "open_draft", empty.Data.CurrentStage)
	require.NotNil(t, empty.Data.CanIssuePaymentLink)
	require.False(t, *empty.Data.CanIssuePaymentLink)
	require.NotNil(t, empty.Data.CanIssuePreviewPaymentLink)
	require.False(t, *empty.Data.CanIssuePreviewPaymentLink)
	require.NotNil(t, empty.Data.PurchaseAvailable)
	require.False(t, *empty.Data.PurchaseAvailable)
	require.NotNil(t, empty.Data.NewCommitmentAllowed)
	require.False(t, *empty.Data.NewCommitmentAllowed)

	var outcome struct {
		Data struct {
			ID       string `json:"id"`
			Revision int64  `json:"revision"`
		} `json:"data"`
	}
	client.decode(client.post(draftPath, withNewCommand(headers), nil, http.StatusOK), &outcome)
	require.NotEmpty(t, outcome.Data.ID)

	selection, err := json.Marshal(map[string]any{
		"application_id": outcome.Data.ID, "expected_revision": outcome.Data.Revision, "sales_channel_id": "synthetic-social-channel",
	})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(headers),
		body: string(selection), status: http.StatusOK,
	}), &outcome)

	var selected wizardState
	client.decode(get(headers, http.StatusOK), &selected)
	require.Equal(t, "seal_draft", selected.Data.CurrentStage)
	require.Contains(t, string(selected.Data.Draft), outcome.Data.ID)

	seal, err := json.Marshal(map[string]any{"application_id": outcome.Data.ID, "expected_revision": outcome.Data.Revision})
	require.NoError(t, err)
	const concurrentSeals = 6
	responses := make(chan *httptest.ResponseRecorder, concurrentSeals)
	start := make(chan struct{})
	for i := 0; i < concurrentSeals; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1"+draftPath+"/seal", strings.NewReader(string(seal)))
		req.Header.Set("Content-Type", "application/json")
		for name, value := range withNewCommand(headers) {
			req.Header.Set(name, value)
		}

		go func() {
			<-start
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			responses <- response
		}()
	}
	close(start)
	for range concurrentSeals {
		result := <-responses
		require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	}
	var resumed wizardState
	client.decode(get(headers, http.StatusOK), &resumed)
	require.Equal(t, "master_issuance_pending", resumed.Data.CurrentStage)
	require.Contains(t, string(resumed.Data.Draft), outcome.Data.ID)
	require.Contains(t, string(resumed.Data.MerchantProfile), "pending_review")
	require.NotNil(t, resumed.Data.CanIssuePaymentLink)
	require.False(t, *resumed.Data.CanIssuePaymentLink)

	// Automatic activation verifies the exact owned Point and does not turn a
	// sealed application or a read grant into sales authority.
	activation := "/merchant/acceptance-points/" + uuid.NewString() + "/activate"
	readOnly := onboardingWorkspaceHeaders(localFakeProviderActor(permission.MerchantParticipationsReadMerchant), merchant, wide)
	client.post(activation, withNewCommand(readOnly), map[string]any{"expected_revision": 0}, http.StatusForbidden)
	client.post(activation, withNewCommand(headers), map[string]any{"expected_revision": 0}, http.StatusNotFound)
	var again wizardState
	client.decode(get(headers, http.StatusOK), &again)
	require.Equal(t, resumed, again)

	other := onboardingWorkspaceHeaders(actor, model.ExternalMerchantID(uuid.New()), wide)
	var isolated wizardState
	client.decode(get(other, http.StatusOK), &isolated)
	require.Equal(t, "open_draft", isolated.Data.CurrentStage)
	require.NotContains(t, string(isolated.Data.Draft), outcome.Data.ID)

	var profiles, outlets, agreements int
	err = db.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id=$1),
		       (SELECT count(*) FROM bnpl.merchant_outlets),
		       (SELECT count(*) FROM bnpl.agreements)`, merchant).Scan(&profiles, &outlets, &agreements)
	require.NoError(t, err)
	require.Equal(t, 1, profiles)
	require.Zero(t, outlets)
	require.Zero(t, agreements)
}

func verifyWizardDocumentDiscovery(
	t *testing.T,
	client onboardingHTTP,
	merchant model.ExternalMerchantID,
	master model.AgreementID,
	point model.MerchantAcceptancePointID,
	annex model.AgreementID,
	digest string,
) {
	t.Helper()

	actor := localFakeProviderActor(permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant)
	headers := onboardingWorkspaceHeaders(actor, merchant, model.MerchantOutletScope{Kind: model.AllMerchantOutlets})
	type document struct {
		ID           model.AgreementID `json:"id"`
		Digest       string            `json:"document_sha256"`
		Acknowledged bool              `json:"acknowledged"`
	}
	var wizard struct {
		Data struct {
			Master document `json:"master_agreement"`
			Points []struct {
				ID    model.MerchantAcceptancePointID `json:"id"`
				Annex []document                      `json:"annexes"`
			} `json:"acceptance_points"`
			CanIssuePaymentLink *bool `json:"can_issue_payment_link"`
		} `json:"data"`
	}
	client.decode(callFakePartnerCheckout(t, client.router, fakePartnerRequest{
		method:  http.MethodGet,
		path:    "/api/v1/merchant/onboarding/status",
		headers: headers,
		status:  http.StatusOK,
	}), &wizard)

	require.Equal(t, master, wizard.Data.Master.ID)
	require.True(t, wizard.Data.Master.Acknowledged)

	readerWithoutAgreements := localFakeProviderActor(permission.MerchantParticipationsReadMerchant)
	restricted := callFakePartnerCheckout(t, client.router, fakePartnerRequest{
		method:  http.MethodGet,
		path:    "/api/v1/merchant/onboarding/status",
		headers: onboardingWorkspaceHeaders(readerWithoutAgreements, merchant, model.MerchantOutletScope{Kind: model.AllMerchantOutlets}),
		status:  http.StatusOK,
	})
	require.Contains(t, restricted.Body.String(), "restricted")
	require.NotContains(t, restricted.Body.String(), master.String())
	require.NotContains(t, restricted.Body.String(), annex.String())
	require.NotContains(t, restricted.Body.String(), digest)

	require.NotNil(t, wizard.Data.CanIssuePaymentLink)
	require.False(t, *wizard.Data.CanIssuePaymentLink)
	for _, item := range wizard.Data.Points {
		if item.ID == point {
			require.Contains(t, item.Annex, document{ID: annex, Digest: digest, Acknowledged: true})
			return
		}
	}

	t.Fatalf("point %s not found in merchant status", point)
}
