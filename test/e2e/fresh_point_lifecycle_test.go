//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// verifyFreshPointLifecycle exercises the real HTTP entry points and core
// lifecycle transitions against the clean Merchant that published a link.
func verifyFreshPointLifecycle(t *testing.T, _ context.Context, _ *bootstrap.App, client onboardingHTTP, headers map[string]string, actor permission.AuthContext, firstDraft, secondDraft model.MerchantOnboardingDraftID, point model.MerchantAcceptancePointID, plan model.FinancingPlanID, version model.FinancingPlanVersionID) {
	t.Helper()

	merchant, err := model.ParseExternalMerchantID(headers[header.AuthMerchantID])
	require.NoError(t, err)
	merchantPath := "/merchant/onboarding/points/" + point.String() + "/lifecycle"
	adminPath := "/admin/merchant/onboarding-points/" + point.String() + "/lifecycle"
	admin := localFakeProviderActor(permission.MerchantParticipationsManageAny)
	type lifecycleData struct {
		merchantparticipationuc.PointLifecycleOutput
		ActorType string `json:"actor_type"`
	}
	transition := func(path string, reqHeaders map[string]string, expected int64, to model.MerchantAcceptancePointStatus, owner bool, expectedStatus int) lifecycleData {
		body := map[string]any{
			"expected_revision": expected, "status": to, "reason": "Synthetic merchant lifecycle verification",
		}
		if owner {
			body["external_merchant_id"] = merchant
		}

		rr := client.post(path, reqHeaders, body, expectedStatus)
		if expectedStatus != http.StatusOK {
			return lifecycleData{}
		}

		var bodyOut struct {
			Data lifecycleData `json:"data"`
		}
		client.decode(rr, &bodyOut)
		return bodyOut.Data
	}
	advance := func(draft model.MerchantOnboardingDraftID) (merchantparticipationuc.OnboardingWizardStatus, []string, string) {
		var result struct {
			Data struct {
				Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
				Stages     []string                                       `json:"performed_stages"`
				WaitingFor string                                         `json:"waiting_for"`
			} `json:"data"`
		}
		client.decode(client.post("/merchant/onboarding/applications/"+draft.String()+"/advance", headers, nil, http.StatusOK), &result)
		return result.Data.Wizard, result.Data.Stages, result.Data.WaitingFor
	}

	command := withNewCommand(headers)
	suspended := transition(merchantPath, command, 1, model.SuspendedAcceptancePointStatus, false, http.StatusOK)
	require.EqualValues(t, 2, suspended.Revision)
	require.Equal(t, "merchant", suspended.ActorType)
	require.Equal(t, actor.SubjectID, suspended.Actor)
	replay := transition(merchantPath, command, 1, model.SuspendedAcceptancePointStatus, false, http.StatusOK)
	require.Equal(t, suspended, replay, "exact HTTP command replay preserves the durable receipt")
	transition(merchantPath, withNewCommand(headers), 1, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)

	foreign := onboardingWorkspaceHeaders(actor, model.ExternalMerchantID(uuid.New()), model.MerchantOutletScope{Kind: model.AllMerchantOutlets})
	transition(merchantPath, withNewCommand(foreign), 2, model.PendingReadinessAcceptancePointStatus, false, http.StatusNotFound)
	transition(adminPath, withNewCommand(headers), 2, model.PendingReadinessAcceptancePointStatus, true, http.StatusForbidden)

	stopped, _, waitingFor := advance(firstDraft)
	require.Equal(t, "review_required", waitingFor)
	require.Equal(t, "acceptance_point_blocked", stopped.CurrentStage)
	require.False(t, stopped.PurchaseAvailable)
	require.False(t, stopped.CanIssuePaymentLink)
	require.True(t, stopped.OnboardingComplete, "historical completion is not current sales authority")
	resumed := transition(merchantPath, withNewCommand(headers), 2, model.PendingReadinessAcceptancePointStatus, false, http.StatusOK)
	require.EqualValues(t, 3, resumed.Revision)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, resumed.To, "resume cannot directly authorize a sale")
	reactivated, stages, _ := advance(firstDraft)
	require.Equal(t, []string{"point_activation_pending"}, stages)
	require.False(t, reactivated.PurchaseAvailable, "link bound to the old activation revision must not silently reactivate")
	require.True(t, reactivated.CanIssuePaymentLink)
	client.post("/merchant/payment/links", withNewCommand(headers), map[string]any{"point_id": point, "expected_activation_revision": 4, "plan_id": plan, "plan_version_id": version}, http.StatusCreated)
	published, _, waitingFor := advance(firstDraft)
	require.Equal(t, "complete", waitingFor)
	require.True(t, published.PurchaseAvailable)

	held := transition(adminPath, onboardingCommand(admin), 4, model.SuspendedAcceptancePointStatus, true, http.StatusOK)
	require.Equal(t, "admin", held.ActorType)
	require.Equal(t, admin.SubjectID, held.Actor)
	require.EqualValues(t, 5, held.Revision)
	transition(merchantPath, withNewCommand(headers), 5, model.PendingReadinessAcceptancePointStatus, false, http.StatusForbidden)
	resumed = transition(adminPath, onboardingCommand(admin), 5, model.PendingReadinessAcceptancePointStatus, true, http.StatusOK)
	require.EqualValues(t, 6, resumed.Revision)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, resumed.To)
	reactivated, stages, _ = advance(firstDraft)
	require.Equal(t, []string{"point_activation_pending"}, stages)
	require.False(t, reactivated.PurchaseAvailable)
	require.True(t, reactivated.CanIssuePaymentLink)
	client.post("/merchant/payment/links", withNewCommand(headers), map[string]any{"point_id": point, "expected_activation_revision": 7, "plan_id": plan, "plan_version_id": version}, http.StatusCreated)
	_, _, waitingFor = advance(firstDraft)
	require.Equal(t, "complete", waitingFor)

	// The operator reads only the exact application audit; merchant headers
	// are not sufficient for the administrative resource.
	adminReader := localFakeProviderActor(permission.MerchantParticipationsReadAny)
	detailPath := "/api/v1/admin/merchant/onboarding-applications/" + secondDraft.String() + "?external_merchant_id=" + merchant.String()
	detail := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: detailPath, headers: onboardingHeaders(adminReader), status: http.StatusOK})
	var adminDetail struct {
		Data struct {
			Review model.OnboardingApplicationReview `json:"review"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &adminDetail))
	require.Equal(t, secondDraft, adminDetail.Data.Review.DraftID)
	require.Equal(t, model.RejectedOnboardingReviewStatus, adminDetail.Data.Review.Status)
	callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: detailPath, headers: headers, status: http.StatusForbidden})
	_, _, waitingFor = advance(secondDraft)
	require.Equal(t, "rejected", waitingFor)

	terminated := transition(merchantPath, withNewCommand(headers), 7, model.TerminatedAcceptancePointStatus, false, http.StatusOK)
	require.EqualValues(t, 8, terminated.Revision)
	transition(merchantPath, withNewCommand(headers), 8, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
	final, _, _ := advance(firstDraft)
	require.False(t, final.PurchaseAvailable)
}
