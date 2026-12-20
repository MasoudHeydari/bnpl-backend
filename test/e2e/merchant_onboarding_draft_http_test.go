//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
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
	const path = "/merchant/onboarding-draft"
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
		"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-social-channel",
	})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1" + path + "/channel",
		headers: withNewCommand(headers), body: string(selection), status: http.StatusOK,
	}), &draft)
	require.EqualValues(t, 2, draft.Data.Revision)
	require.Equal(t, "synthetic-social-channel", draft.Data.ChannelID)

	sealHeaders := withNewCommand(headers)
	seal := map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}
	client.decode(client.post(path+"/seal", sealHeaders, seal, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)
	client.post(path+"/seal", sealHeaders, seal, http.StatusOK)

	admin := localFakeProviderActor(permission.MerchantParticipationsManageAny)
	const bindPath = "/admin/merchant/onboarding-points/bind"
	bindBody := map[string]any{"merchant_id": social, "draft_id": draft.Data.ID, "draft_revision": draft.Data.Revision}
	client.post(bindPath, onboardingCommand(actor), bindBody, http.StatusForbidden)
	client.post(bindPath, onboardingCommand(admin), bindBody, http.StatusNotFound)

	// A pre-existing pending BNPL profile is not authorization to approve sales.
	now := app.Infrastructure.Clock.Now().UTC()
	err = app.Pool.Conn(t.Context(), func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := app.Repos.MerchantProfile.Tx(tx)
			_, err := q.Create(
				ctx, social, "Synthetic Social Shop", model.PendingReviewMerchantStatus,
				[]model.FundingModel{}, []model.SettlementModel{}, []model.Currency{},
				model.HighRiskTier, 0, "", 0, model.IRJurisdiction, now, now,
			)
			return err
		})
	})
	require.NoError(t, err)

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

	const path = "/admin/merchant/onboarding-points/eligibility"
	body := map[string]any{
		"merchant_id": merchant, "point_id": point, "plan_id": plan,
		"plan_version_id": version, "status": "approved",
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
			Channel  string `json:"channel"`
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
