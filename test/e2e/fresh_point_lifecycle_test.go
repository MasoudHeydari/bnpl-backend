//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
func verifyFreshPointLifecycle(t *testing.T, ctx context.Context, app *bootstrap.App, client onboardingHTTP, headers map[string]string, actor permission.AuthContext, firstDraft, secondDraft model.MerchantOnboardingDraftID, point model.MerchantAcceptancePointID, plan model.FinancingPlanID, version model.FinancingPlanVersionID) {
	t.Helper()

	merchant, err := model.ParseExternalMerchantID(headers[header.AuthMerchantID])
	require.NoError(t, err)
	merchantPath := "/merchant/acceptance-points/" + point.String() + "/lifecycle"
	adminPath := "/admin/merchant/acceptance-points/" + point.String() + "/lifecycle"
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
	advance := func(draft model.MerchantOnboardingDraftID) (wireOnboardingStatus, []string, string) {
		var result struct {
			Data struct {
				Wizard     wireOnboardingStatus `json:"onboarding_status"`
				Stages     []string             `json:"performed_stages"`
				WaitingFor string               `json:"waiting_for"`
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
	client.post("/merchant/payment-links", withNewCommand(headers), map[string]any{"acceptance_point_id": point, "expected_activation_revision": 4}, http.StatusCreated)
	published, _, waitingFor := advance(firstDraft)
	require.Equal(t, "complete", waitingFor)
	require.True(t, published.PurchaseAvailable)

	held := transition(adminPath, onboardingCommand(admin), 4, model.SuspendedAcceptancePointStatus, true, http.StatusOK)
	require.Equal(t, "admin", held.ActorType)
	require.Equal(t, admin.SubjectID, held.Actor)
	require.EqualValues(t, 5, held.Revision)
	transition(merchantPath, withNewCommand(headers), 5, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
	transition(adminPath, onboardingCommand(admin), 5, model.PendingReadinessAcceptancePointStatus, true, http.StatusConflict)
	require.False(t, held.DecisionID.IsZero())

	requestPath := "/merchant/acceptance-points/" + point.String() + "/suspension-reviews"
	type reviewWire struct {
		Data struct {
			ID                 uuid.UUID        `json:"id"`
			Status             string           `json:"status"`
			ResolutionDecision model.DecisionID `json:"resolution_decision_id"`
		} `json:"data"`
	}
	request := map[string]any{"suspension_decision_id": held.DecisionID, "explanation": "Synthetic exact channel review request"}
	requestKey := withNewCommand(headers)
	var firstReview reviewWire
	client.decode(client.post(requestPath, requestKey, request, http.StatusOK), &firstReview)
	require.Equal(t, "pending", firstReview.Data.Status)
	queuePath := "/api/v1/admin/merchant/acceptance-point-suspension-reviews"
	queueActor := localFakeProviderActor(permission.MerchantParticipationsReadAny)
	callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: queuePath, headers: headers, status: http.StatusForbidden})
	queue := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: queuePath + "?status=pending&external_merchant_id=" + merchant.String(), headers: onboardingHeaders(queueActor), status: http.StatusOK})
	require.Contains(t, queue.Body.String(), firstReview.Data.ID.String())
	require.Contains(t, queue.Body.String(), point.String())
	var replayedReview reviewWire
	client.decode(client.post(requestPath, requestKey, request, http.StatusOK), &replayedReview)
	require.Equal(t, firstReview, replayedReview)
	client.post(requestPath, withNewCommand(headers), request, http.StatusConflict)

	resolvePath := func(id uuid.UUID) string {
		return "/admin/merchant/acceptance-points/" + point.String() + "/suspension-reviews/" + id.String() + "/decision"
	}
	decisionBody := map[string]any{"external_merchant_id": merchant, "suspension_decision_id": held.DecisionID, "expected_revision": 5,
		"resolution": "rejected", "public_reason": "Please supply evidence", "internal_note": "private test operator note"}
	client.post(resolvePath(firstReview.Data.ID), withNewCommand(headers), decisionBody, http.StatusForbidden)
	var rejected reviewWire
	client.decode(client.post(resolvePath(firstReview.Data.ID), onboardingCommand(admin), decisionBody, http.StatusOK), &rejected)
	require.Equal(t, "rejected", rejected.Data.Status)
	require.False(t, rejected.Data.ResolutionDecision.IsZero())
	transition(merchantPath, withNewCommand(headers), 5, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
	var secondReview reviewWire
	client.decode(client.post(requestPath, withNewCommand(headers), request, http.StatusOK), &secondReview)
	require.NotEqual(t, firstReview.Data.ID, secondReview.Data.ID)
	decisionBody["resolution"] = "approved"
	decisionBody["public_reason"] = "Verified correction"
	client.post(resolvePath(firstReview.Data.ID), onboardingCommand(admin), decisionBody, http.StatusConflict)
	var approved reviewWire
	approveKey := onboardingCommand(admin)
	client.decode(client.post(resolvePath(secondReview.Data.ID), approveKey, decisionBody, http.StatusOK), &approved)
	require.Equal(t, "approved", approved.Data.Status)
	require.False(t, approved.Data.ResolutionDecision.IsZero())
	client.decode(client.post(resolvePath(secondReview.Data.ID), approveKey, decisionBody, http.StatusOK), &replayedReview)
	require.Equal(t, approved, replayedReview)

	// Merchant reads the same public result but never the internal operator note.
	merchantRead := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1" + merchantPath, headers: headers, status: http.StatusOK})
	require.NotContains(t, merchantRead.Body.String(), "private test operator note")
	require.NotContains(t, merchantRead.Body.String(), `"internal_note"`)
	adminReadActor := localFakeProviderActor(permission.MerchantParticipationsReadAny)
	adminRead := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1" + adminPath + "?external_merchant_id=" + merchant.String(), headers: onboardingHeaders(adminReadActor), status: http.StatusOK})
	require.Contains(t, adminRead.Body.String(), "private test operator note")
	queue = callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: queuePath + "?review_id=" + firstReview.Data.ID.String() + "&status=rejected", headers: onboardingHeaders(queueActor), status: http.StatusOK})
	require.Contains(t, queue.Body.String(), firstReview.Data.ID.String())
	require.NotContains(t, queue.Body.String(), secondReview.Data.ID.String())
	require.Contains(t, queue.Body.String(), "private test operator note")
	queue = callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: queuePath + "?acceptance_point_id=" + point.String() + "&limit=1", headers: onboardingHeaders(queueActor), status: http.StatusOK})
	var reviewPage struct {
		Data []struct {
			Review struct {
				ID uuid.UUID `json:"id"`
			} `json:"review"`
		} `json:"data"`
		Meta struct {
			Pagination struct {
				HasNext bool `json:"has_next"`
				Keyset  struct {
					AfterID   string `json:"next_after_id"`
					AfterTime string `json:"next_after_created_at"`
				} `json:"keyset"`
			} `json:"pagination"`
		} `json:"meta"`
	}
	client.decode(queue, &reviewPage)
	require.Len(t, reviewPage.Data, 1)
	firstPageID := reviewPage.Data[0].Review.ID
	require.True(t, reviewPage.Meta.Pagination.HasNext)
	require.Equal(t, firstPageID.String(), reviewPage.Meta.Pagination.Keyset.AfterID)
	require.NotEmpty(t, reviewPage.Meta.Pagination.Keyset.AfterTime)
	queue = callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: queuePath + "?acceptance_point_id=" + point.String() + "&limit=1&after_id=" + reviewPage.Meta.Pagination.Keyset.AfterID + "&after_created_at=" + reviewPage.Meta.Pagination.Keyset.AfterTime, headers: onboardingHeaders(queueActor), status: http.StatusOK})
	client.decode(queue, &reviewPage)
	require.Len(t, reviewPage.Data, 1)
	require.ElementsMatch(t, []uuid.UUID{firstReview.Data.ID, secondReview.Data.ID}, []uuid.UUID{firstPageID, reviewPage.Data[0].Review.ID})
	require.False(t, reviewPage.Meta.Pagination.HasNext)

	// Approved review schedules the existing exact continuation, not an
	// invented activation or a new application.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	reactivated, _, _ = advance(firstDraft)
	require.False(t, reactivated.PurchaseAvailable)
	require.True(t, reactivated.CanIssuePaymentLink)
	client.post("/merchant/payment-links", withNewCommand(headers), map[string]any{"acceptance_point_id": point, "expected_activation_revision": 7}, http.StatusCreated)
	_, _, waitingFor = advance(firstDraft)
	require.Equal(t, "complete", waitingFor)

	// The operator reads only the exact application audit; merchant headers
	// are not sufficient for the administrative resource.
	adminReader := localFakeProviderActor(permission.MerchantParticipationsReadAny)
	detailPath := "/api/v1/admin/merchant/onboarding/applications/" + secondDraft.String() + "?external_merchant_id=" + merchant.String()
	detail := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: detailPath, headers: onboardingHeaders(adminReader), status: http.StatusOK})
	var adminDetail struct {
		Data struct {
			Review wireApplicationReview `json:"review"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &adminDetail))
	require.Equal(t, secondDraft, adminDetail.Data.Review.DraftID)
	require.Equal(t, model.RejectedOnboardingReviewStatus, adminDetail.Data.Review.Status)
	callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: detailPath, headers: headers, status: http.StatusForbidden})
	secondStatus, _, waitingFor := advance(secondDraft)
	require.Equal(t, "rejected", waitingFor)
	firstStatus, _, _ := advance(firstDraft)
	require.NotNil(t, firstStatus.Draft)
	require.NotNil(t, secondStatus.Draft)
	require.NotEqual(t, firstStatus.Draft.Channel, secondStatus.Draft.Channel)
	// Open an editable draft while the channel is healthy. A subsequently
	// committed hold must deny both seal and fresh selection on that channel.
	var laterDraft struct {
		Data wireOnboardingDraft `json:"data"`
	}
	const draftPath = "/merchant/onboarding/draft"
	client.decode(client.post(draftPath+"?start_new=true", withNewCommand(headers), nil, http.StatusOK), &laterDraft)
	selectChannel := func(channel model.ExternalSalesChannelID, status int) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]any{"draft_id": laterDraft.Data.ID, "expected_revision": laterDraft.Data.Revision, "sales_channel_id": channel})
		require.NoError(t, err)
		return callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(headers), body: string(body), status: status})
	}
	client.decode(selectChannel(firstStatus.Draft.Channel, http.StatusOK), &laterDraft)

	// Independent requests with the same expected revision compete on the real
	// PostgreSQL merchant fence. No second hold can be created for that generation.
	concurrent := func(path string, body map[string]any, first, second map[string]string) [2]*httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var result [2]*httptest.ResponseRecorder
		for idx, requestHeaders := range []map[string]string{first, second} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				req := httptest.NewRequest(http.MethodPost, "/api/v1"+path, strings.NewReader(string(raw)))
				req.Header.Set("Content-Type", "application/json")
				for k, v := range requestHeaders {
					req.Header.Set(k, v)
				}
				rr := httptest.NewRecorder()
				client.router.ServeHTTP(rr, req)
				result[idx] = rr
			}()
		}
		close(start)
		wg.Wait()
		return result
	}
	secondAdmin := localFakeProviderActor(permission.MerchantParticipationsManageAny)
	responses := concurrent(adminPath, map[string]any{"expected_revision": 7, "status": "suspended", "reason": "new hold generation", "external_merchant_id": merchant}, onboardingCommand(admin), onboardingCommand(secondAdmin))
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, []int{responses[0].Code, responses[1].Code})
	var secondHold struct {
		Data lifecycleData `json:"data"`
	}
	for _, rr := range responses {
		if rr.Code == http.StatusOK {
			client.decode(rr, &secondHold)
		}
	}
	require.EqualValues(t, 8, secondHold.Data.Revision)
	require.NotEqual(t, held.DecisionID, secondHold.Data.DecisionID)
	blockedSeal := client.post(draftPath+"/seal", withNewCommand(headers), map[string]any{"draft_id": laterDraft.Data.ID, "expected_revision": laterDraft.Data.Revision}, http.StatusConflict)
	require.Contains(t, blockedSeal.Body.String(), "POINT_CHANNEL_ADMINISTRATIVELY_SUSPENDED")
	blockedSelection := selectChannel(firstStatus.Draft.Channel, http.StatusConflict)
	require.Contains(t, blockedSelection.Body.String(), "POINT_CHANNEL_ADMINISTRATIVELY_SUSPENDED")
	client.decode(selectChannel(secondStatus.Draft.Channel, http.StatusOK), &laterDraft)
	require.Equal(t, secondStatus.Draft.Channel, laterDraft.Data.Channel)
	// Exact replay of the old approved request returns history, but never clears
	// the later suspension. A fresh command on the old request conflicts.
	client.decode(client.post(resolvePath(secondReview.Data.ID), approveKey, decisionBody, http.StatusOK), &replayedReview)
	require.Equal(t, approved, replayedReview)
	client.post(resolvePath(secondReview.Data.ID), onboardingCommand(admin), decisionBody, http.StatusConflict)
	transition(merchantPath, withNewCommand(headers), 8, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
	request["suspension_decision_id"] = secondHold.Data.DecisionID
	responses = concurrent(requestPath, request, withNewCommand(headers), withNewCommand(headers))
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, []int{responses[0].Code, responses[1].Code})
	var currentReview reviewWire
	for _, rr := range responses {
		if rr.Code == http.StatusOK {
			client.decode(rr, &currentReview)
		}
	}
	require.Equal(t, "pending", currentReview.Data.Status)

	terminated := transition(merchantPath, withNewCommand(headers), 8, model.TerminatedAcceptancePointStatus, false, http.StatusOK)
	require.EqualValues(t, 9, terminated.Revision)
	transition(merchantPath, withNewCommand(headers), 9, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
	decisionBody["suspension_decision_id"] = secondHold.Data.DecisionID
	decisionBody["expected_revision"] = 9
	responses = concurrent(resolvePath(currentReview.Data.ID), decisionBody, onboardingCommand(admin), onboardingCommand(secondAdmin))
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, []int{responses[0].Code, responses[1].Code})
	final, _, _ := advance(firstDraft)
	require.False(t, final.PurchaseAvailable)
	transition(merchantPath, withNewCommand(headers), 9, model.PendingReadinessAcceptancePointStatus, false, http.StatusConflict)
}
