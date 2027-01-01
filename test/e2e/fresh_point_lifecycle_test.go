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
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// verifyFreshPointLifecycle exercises the real HTTP entry points and core
// lifecycle transitions against the clean Merchant that published a link.
func verifyFreshPointLifecycle(t *testing.T, ctx context.Context, app *bootstrap.App, db *pgxpool.Pool, client onboardingHTTP, headers map[string]string, actor permission.AuthContext, firstDraft, secondDraft model.MerchantOnboardingDraftID, point model.MerchantAcceptancePointID, plan model.FinancingPlanID, version model.FinancingPlanVersionID) {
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

	// Approval clears the exact restriction, not the independent readiness
	// gates. These probes mutate only external fixture responses, not local
	// agreement/consent/lifecycle rows. No failed probe may activate the Point.
	assertPending := func() {
		var out struct {
			Data struct {
				Status   model.MerchantAcceptancePointStatus `json:"status"`
				Revision int64                               `json:"lifecycle_revision"`
			} `json:"data"`
		}
		client.decode(callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1" + merchantPath, headers: headers, status: http.StatusOK}), &out)
		require.Equal(t, model.PendingReadinessAcceptancePointStatus, out.Data.Status)
		require.EqualValues(t, 6, out.Data.Revision)
	}
	tryActivation := func() error {
		_, err := app.AutoActivateMerchantPoint(ctx, merchantparticipationuc.AutoActivatePointInput{
			CommandID: uuid.New(), PointID: point, ExpectedRevision: 6, Auth: actor,
			SelectedPlans: []model.PointActivationPlanSelection{{PlanID: plan, PlanVersionID: version}},
		})
		return err
	}
	assertPending()
	t.Run("approved resumption still requires valid sales channel", func(t *testing.T) {
		original := app.External.MerchantSalesChannels
		app.External.MerchantSalesChannels = inactiveResumptionChannel{SalesChannelReferenceClient: original}
		defer func() { app.External.MerchantSalesChannels = original }()
		require.ErrorContains(t, tryActivation(), "inspect provider readiness")
		assertPending()
	})
	t.Run("approved resumption still requires verified destination", func(t *testing.T) {
		original := app.External.CheckoutPaymentClient
		fault := &pointConfirmationRPCObserver{Client: original}
		fault.destination.Store(&model.SettlementDestinationReference{})
		app.External.CheckoutPaymentClient = fault
		defer func() { app.External.CheckoutPaymentClient = original }()
		require.ErrorContains(t, tryActivation(), "inspect provider readiness")
		require.Zero(t, fault.writes.Load())
		assertPending()
	})
	t.Run("approved resumption cannot reuse consent for changed contracting party", func(t *testing.T) {
		original := app.External.MerchantReferenceClient
		app.External.MerchantReferenceClient = changedResumptionParty{ReferenceClient: original}
		defer func() { app.External.MerchantReferenceClient = original }()
		require.ErrorContains(t, tryActivation(), "contracting party changed between checks")
		assertPending()
	})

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
		body, err := json.Marshal(map[string]any{"application_id": laterDraft.Data.ID, "expected_revision": laterDraft.Data.Revision, "sales_channel_id": channel})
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
	// An operator suspension imposed on a voluntarily paused Point must
	// create the independent channel hold without inventing another state
	// transition. Two concurrent administrators still have one winner.
	selfPaused := transition(merchantPath, withNewCommand(headers), 7, model.SuspendedAcceptancePointStatus, false, http.StatusOK)
	require.EqualValues(t, 8, selfPaused.Revision)
	secondAdmin := localFakeProviderActor(permission.MerchantParticipationsManageAny)
	responses := concurrent(adminPath, map[string]any{"expected_revision": 8, "status": "suspended", "reason": "new hold generation", "external_merchant_id": merchant}, onboardingCommand(admin), onboardingCommand(secondAdmin))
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
	blockedSeal := client.post(draftPath+"/seal", withNewCommand(headers), map[string]any{"application_id": laterDraft.Data.ID, "expected_revision": laterDraft.Data.Revision}, http.StatusConflict)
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

	// Verify persisted audit rather than relying solely on HTTP responses.
	// Nine transitions, two separate rejections/approvals outside a transition
	// and the independent administrative escalation account for the Decisions.
	var events, holds, reviews, decisions, referenced int
	require.NoError(t, db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1),
		(SELECT count(*) FROM bnpl.merchant_point_channel_suspensions WHERE acceptance_point_id=$1),
		(SELECT count(*) FROM bnpl.merchant_point_suspension_reviews r JOIN bnpl.merchant_point_channel_suspensions s ON s.decision_id=r.suspension_decision_id WHERE s.acceptance_point_id=$1),
		(SELECT count(*) FROM bnpl.decisions WHERE target_type='merchant_acceptance_point' AND target_id=$1),
		(SELECT count(*) FROM (
			SELECT decision_id FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1
			UNION SELECT decision_id FROM bnpl.merchant_point_channel_suspensions WHERE acceptance_point_id=$1
			UNION SELECT r.resolution_decision_id FROM bnpl.merchant_point_suspension_reviews r JOIN bnpl.merchant_point_channel_suspensions s ON s.decision_id=r.suspension_decision_id WHERE s.acceptance_point_id=$1 AND r.resolution_decision_id IS NOT NULL
		) d)`, point).Scan(&events, &holds, &reviews, &decisions, &referenced))
	require.Equal(t, 9, events)
	require.Equal(t, 2, holds)
	require.Equal(t, 3, reviews)
	require.Equal(t, 12, decisions)
	require.Equal(t, decisions, referenced, "replay must not create duplicate or orphan Decisions")
	auditPath := "/api/v1" + adminPath + "?external_merchant_id=" + merchant.String()
	beforeRestart := callFakePartnerCheckout(t, client.router, fakePartnerRequest{method: http.MethodGet, path: auditPath, headers: onboardingHeaders(adminReadActor), status: http.StatusOK})
	var beforeData struct {
		Data json.RawMessage `json:"data"`
	}
	client.decode(beforeRestart, &beforeData)
	storageRoot := app.Config.Infrastructure.ObjectStorage.Filesystem.RootDir
	require.NoError(t, app.Close())
	restarted := newFakeProviderApp(t, true, func(cfg *config.Config) { cfg.Infrastructure.ObjectStorage.Filesystem.RootDir = storageRoot })
	restartedRouter := newFakeProviderEngine(t, restarted)
	afterRestart := callFakePartnerCheckout(t, restartedRouter, fakePartnerRequest{method: http.MethodGet, path: auditPath, headers: onboardingHeaders(adminReadActor), status: http.StatusOK})
	var afterData struct {
		Data json.RawMessage `json:"data"`
	}
	client.decode(afterRestart, &afterData)
	require.JSONEq(t, string(beforeData.Data), string(afterData.Data))
}

// External source faults keep all BNPL repositories and contract gates real.
type inactiveResumptionChannel struct {
	extmerchant.SalesChannelReferenceClient
}

func (c inactiveResumptionChannel) GetSalesChannel(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (extmerchant.SalesChannelReference, error) {
	ref, err := c.SalesChannelReferenceClient.GetSalesChannel(ctx, owner, channel)
	if err == nil {
		ref.Status = model.InactiveSalesChannel
	}
	return ref, err
}

type changedResumptionParty struct{ extmerchant.ReferenceClient }

func (c changedResumptionParty) GetMerchant(ctx context.Context, owner model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	ref, err := c.ReferenceClient.GetMerchant(ctx, owner)
	if err == nil {
		ref.ContractingSubjectID = model.ExternalSubjectID(uuid.New())
		ref.AggregateVersion++
	}
	return ref, err
}
