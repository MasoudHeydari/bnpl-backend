//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestE2E_DevelopmentMerchantOnboardingDraftUsesMerchantReference(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	_ = fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, false)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	social, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	actor := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant)
	wide := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	narrow := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets}
	headers := onboardingWorkspaceHeaders(actor, social, wide)
	verifyOnboardingSalesChannels(t, router, social, actor, wide, narrow)
	const path = "/merchant/onboarding/draft"
	client.post(path, withNewCommand(onboardingWorkspaceHeaders(actor, social, narrow)), nil, http.StatusForbidden)

	var draft struct {
		Data struct {
			ID        string `json:"id"`
			Revision  int64  `json:"revision"`
			ChannelID string `json:"sales_channel_id"`
			Sealed    bool   `json:"sealed"`
		}
	}
	client.decode(client.post(path, withNewCommand(headers), nil, http.StatusOK), &draft)
	require.NotEmpty(t, draft.Data.ID)
	require.EqualValues(t, 1, draft.Data.Revision)
	require.False(t, draft.Data.Sealed)

	other := onboardingWorkspaceHeaders(actor, model.ExternalMerchantID(uuid.New()), wide)
	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1" + path, headers: other, status: http.StatusNotFound,
	})

	selection, err := json.Marshal(map[string]any{
		"application_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-social-channel",
	})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1" + path + "/sales-channel",
		headers: withNewCommand(headers), body: string(selection), status: http.StatusOK,
	}), &draft)
	require.EqualValues(t, 2, draft.Data.Revision)
	require.Equal(t, "synthetic-social-channel", draft.Data.ChannelID)

	sealHeaders := withNewCommand(headers)
	seal := map[string]any{"application_id": draft.Data.ID, "expected_revision": draft.Data.Revision}
	client.decode(client.post(path+"/seal", sealHeaders, seal, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)
	client.post(path+"/seal", sealHeaders, seal, http.StatusOK)
	client.post(path+"/seal", withNewCommand(headers), seal, http.StatusOK)
	client.post(path+"/seal", withNewCommand(other), seal, http.StatusNotFound)

	var profileStatus model.MerchantStatus
	var fundingModels, settlementModels, currencies string
	var limit uint64
	err = db.QueryRow(t.Context(), `
		SELECT status, funding_models::text, settlement_models::text, currencies::text, max_amount_minor
		FROM bnpl.merchant_profiles WHERE external_merchant_id=$1`, social,
	).Scan(&profileStatus, &fundingModels, &settlementModels, &currencies, &limit)
	require.NoError(t, err)
	require.Equal(t, model.PendingReviewMerchantStatus, profileStatus)
	require.JSONEq(t, "[]", fundingModels)
	require.JSONEq(t, "[]", settlementModels)
	require.JSONEq(t, "[]", currencies)
	require.Zero(t, limit)

	admin := localFakeProviderActor(permission.MerchantParticipationsManageAny)
	const bindPath = "/admin/merchant/onboarding/acceptance-points/bind"
	bindBody := map[string]any{"external_merchant_id": social, "application_id": draft.Data.ID, "expected_draft_revision": draft.Data.Revision}
	client.post(bindPath, onboardingCommand(actor), bindBody, http.StatusForbidden)

	var point struct {
		Data struct {
			ID     model.MerchantAcceptancePointID     `json:"id"`
			Status model.MerchantAcceptancePointStatus `json:"status"`
		}
	}
	bindHeaders := onboardingCommand(admin)
	client.decode(client.post(bindPath, bindHeaders, bindBody, http.StatusOK), &point)
	require.False(t, point.Data.ID.IsZero())
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, point.Data.Status)
	client.post(bindPath, bindHeaders, bindBody, http.StatusOK)

	var plan model.FinancingPlanID
	var version model.FinancingPlanVersionID
	err = db.QueryRow(t.Context(), `
		SELECT p.id, v.id FROM bnpl.financing_plans p
		JOIN bnpl.financing_plan_versions v ON v.plan_id = p.id AND v.version = p.current_version
		WHERE p.status = 'active' AND v.published_at IS NOT NULL ORDER BY p.code LIMIT 1
	`).Scan(&plan, &version)
	require.NoError(t, err)
	verifyDevelopmentPointEligibility(t, client, social, point.Data.ID, plan, version)

	var outlets, agreements int
	err = db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM bnpl.merchant_outlets), (SELECT count(*) FROM bnpl.agreements)").Scan(&outlets, &agreements)
	require.NoError(t, err)
	require.Zero(t, outlets, "the social-only merchant never requires a fake outlet")
	require.Zero(t, agreements, "sealing is not issuance or acceptance")

	// A second application starts only on explicit intent and cannot replace
	// or mutate the first application's sealed channel or point.
	firstDraftID, firstPointID := draft.Data.ID, point.Data.ID
	client.decode(client.post(path+"?start_new=true", withNewCommand(headers), nil, http.StatusOK), &draft)
	require.NotEqual(t, firstDraftID, draft.Data.ID)
	require.False(t, draft.Data.Sealed)
	secondDraftID := draft.Data.ID
	secondSelection, err := json.Marshal(map[string]any{
		"application_id": secondDraftID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-website-channel-active",
	})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1" + path + "/sales-channel",
		headers: withNewCommand(headers), body: string(secondSelection), status: http.StatusOK,
	}), &draft)
	client.decode(client.post(path+"/seal", withNewCommand(headers), map[string]any{
		"application_id": secondDraftID, "expected_revision": draft.Data.Revision,
	}, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)
	client.decode(client.post(bindPath, onboardingCommand(admin), map[string]any{
		"external_merchant_id": social, "application_id": draft.Data.ID, "expected_draft_revision": draft.Data.Revision,
	}, http.StatusOK), &point)
	require.NotEqual(t, firstPointID, point.Data.ID)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, point.Data.Status)

	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1" + path + "?application_id=" + firstDraftID,
		headers: headers, status: http.StatusOK,
	}), &draft)
	require.Equal(t, firstDraftID, draft.Data.ID)
	require.Equal(t, "synthetic-social-channel", draft.Data.ChannelID)
	require.True(t, draft.Data.Sealed)
	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1" + path + "?application_id=" + firstDraftID,
		headers: other, status: http.StatusNotFound,
	})
	var applications, profiles, pointCount int
	err = db.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM bnpl.merchant_onboarding_drafts WHERE external_merchant_id=$1 AND sealed_at IS NOT NULL),
		(SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id=$1),
		(SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE external_merchant_id=$1)`, social).Scan(&applications, &profiles, &pointCount)
	require.NoError(t, err)
	require.Equal(t, 2, applications)
	require.Equal(t, 1, profiles)
	require.Equal(t, 2, pointCount)

	reader := localFakeProviderActor(permission.MerchantParticipationsReadMerchant)
	for _, target := range []struct {
		draftID string
		pointID model.MerchantAcceptancePointID
	}{
		{firstDraftID, firstPointID},
		{secondDraftID, point.Data.ID},
	} {
		path := "/api/v1/merchant/onboarding/status?application_id=" + target.draftID
		var wizard struct {
			Data struct {
				Draft struct {
					ID string `json:"id"`
				} `json:"draft"`
				Points []struct {
					ID       model.MerchantAcceptancePointID `json:"id"`
					Selected bool                            `json:"selected"`
				} `json:"acceptance_points"`
			}
		}
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodGet, path: path,
			headers: onboardingWorkspaceHeaders(reader, social, wide), status: http.StatusOK,
		}), &wizard)
		require.Equal(t, target.draftID, wizard.Data.Draft.ID)
		require.Len(t, wizard.Data.Points, 2)
		for _, p := range wizard.Data.Points {
			require.Equal(t, p.ID == target.pointID, p.Selected)
		}

		callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodGet, path: path,
			headers: onboardingWorkspaceHeaders(reader, model.ExternalMerchantID(uuid.New()), wide), status: http.StatusNotFound,
		})
	}
}

func verifyDevelopmentPointEligibility(
	t *testing.T,
	client onboardingHTTP,
	merchant model.ExternalMerchantID,
	point model.MerchantAcceptancePointID,
	plan model.FinancingPlanID,
	version model.FinancingPlanVersionID,
) {
	t.Helper()

	const path = "/admin/merchant/onboarding/acceptance-points/eligibility"
	body := map[string]any{
		"external_merchant_id": merchant, "acceptance_point_id": point, "financing_plan_id": plan,
		"financing_plan_version_id": version, "status": "approved",
	}

	financing := permission.MerchantFinancingEligibilitiesManageAny
	channel := permission.MerchantPurchaseChannelEligibilitiesManageAny
	for _, missing := range []permission.Permission{financing, channel} {
		client.post(path, onboardingCommand(localFakeProviderActor(missing)), body, http.StatusForbidden)
	}

	admin := localFakeProviderActor(financing, channel)
	var state struct {
		Data struct {
			Status   string `json:"status"`
			Channel  string `json:"purchase_channel"`
			Revision int64  `json:"revision"`
		}
	}
	approve := onboardingCommand(admin)
	client.decode(client.post(path, approve, body, http.StatusOK), &state)
	require.Equal(t, "approved", state.Data.Status)
	require.Equal(t, "payment_link", state.Data.Channel)
	require.EqualValues(t, 1, state.Data.Revision)
	client.post(path, onboardingCommand(admin), body, http.StatusConflict)

	body["status"] = "revoked"
	client.post(path, approve, body, http.StatusConflict)
	client.decode(client.post(path, onboardingCommand(admin), body, http.StatusOK), &state)
	require.Equal(t, "revoked", state.Data.Status)
	require.EqualValues(t, 2, state.Data.Revision)

	body["status"] = "approved"
	client.decode(client.post(path, approve, body, http.StatusOK), &state)
	require.Equal(t, "approved", state.Data.Status)
	require.EqualValues(t, 1, state.Data.Revision, "the receipt replays without issuing another approval")
}

func verifyOnboardingSalesChannels(
	t *testing.T,
	router *gin.Engine,
	merchant model.ExternalMerchantID,
	submitter permission.AuthContext,
	wide model.MerchantOutletScope,
	narrow model.MerchantOutletScope,
) {
	t.Helper()
	const path = "/api/v1/merchant/onboarding/sales-channels"

	reader := localFakeProviderActor(permission.MerchantParticipationsReadMerchant)
	readHeaders := onboardingWorkspaceHeaders(reader, merchant, wide)
	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path,
		headers: onboardingWorkspaceHeaders(submitter, merchant, wide), status: http.StatusForbidden,
	})
	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path,
		headers: onboardingWorkspaceHeaders(reader, merchant, narrow), status: http.StatusForbidden,
	})
	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path + "?page_size=101", headers: readHeaders, status: http.StatusUnprocessableEntity,
	})

	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path + "?page_size=2", headers: readHeaders, status: http.StatusServiceUnavailable,
	})
	response := callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path, headers: readHeaders, status: http.StatusOK,
	})
	require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
	var channels struct {
		Data struct {
			Items []struct {
				ID            string  `json:"sales_channel_id"`
				DisplayName   *string `json:"display_name"`
				Status        string  `json:"status"`
				AccountHandle string  `json:"account_handle"`
				PublicURL     string  `json:"public_url"`
			} `json:"items"`
			Next string `json:"next_page_token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &channels))
	require.Len(t, channels.Data.Items, 3)
	require.Equal(t, "synthetic-social-channel", channels.Data.Items[0].ID)
	require.NotNil(t, channels.Data.Items[0].DisplayName)
	require.Equal(t, "Synthetic social shop", *channels.Data.Items[0].DisplayName)
	require.Equal(t, "test-shop", channels.Data.Items[0].AccountHandle)
	require.Equal(t, "retired", channels.Data.Items[1].Status)
	require.Equal(t, "https://second-shop.example.test", channels.Data.Items[2].PublicURL)

	response = callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path + "?page_size=1", headers: readHeaders, status: http.StatusOK,
	})
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &channels))
	require.Len(t, channels.Data.Items, 1)
	require.Equal(t, "second:synthetic", channels.Data.Next)

	callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: path + "?merchant_id=" + merchant.String(),
		headers: onboardingWorkspaceHeaders(reader, model.ExternalMerchantID(uuid.New()), wide), status: http.StatusNotFound,
	})
}
