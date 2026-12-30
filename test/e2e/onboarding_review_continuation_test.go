//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// TestE2E_ReviewDecisionResumesAcceptedPointWithoutMerchantAdvance verifies
// real persisted consent, a domain-blocked worker, and a durable Admin wake.
func TestE2E_ReviewDecisionResumesAcceptedPointWithoutMerchantAdvance(t *testing.T) {
	for _, action := range []string{"approve", "retry", "reject"} {
		t.Run(action, func(t *testing.T) {
			verifyReviewDecisionContinuation(t, action)
		})
	}
}

func verifyReviewDecisionContinuation(t *testing.T, action string) {
	t.Helper()
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	clk := adapterclock.NewFixed(app.Infrastructure.Clock.Now(), app.Infrastructure.Clock.BusinessLocation())
	useFakeProviderTestClock(t, app, &clk)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	manager := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantHeaders := onboardingWorkspaceHeaders(manager, merchant, scope)
	admin := localFakeProviderActor(permission.AgreementsManageAny, permission.MerchantParticipationsManageAny)
	adminHeaders := onboardingCommand(admin)

	for _, typ := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		var template struct {
			Data struct {
				ID model.AgreementTemplateID `json:"id"`
			}
		}
		code := "fresh_purchase_" + string(typ)
		client.decode(client.post("/admin/agreementtemplates", withNewCommand(adminHeaders), map[string]any{"code": code, "agreement_type": typ, "name": code}, http.StatusCreated), &template)
		path := "/admin/agreementtemplates/" + template.Data.ID.String()
		var version struct {
			Data struct {
				Version int `json:"version"`
			}
		}
		client.decode(client.post(path+"/versions", withNewCommand(adminHeaders), map[string]any{"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>شرایط پذیرنده</h1><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
		client.post(fmt.Sprintf("%s/versions/%d/publish", path, version.Data.Version), withNewCommand(adminHeaders), nil, http.StatusOK)
		client.post(path+"/activate", withNewCommand(adminHeaders), map[string]any{"version": version.Data.Version}, http.StatusOK)
	}

	seedAnnexProvisioningPolicy(t, ctx, app)
	// Platform defaults are established before any Merchant draft exists.
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantcommission.FamilyCode,
		`{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`,
	)
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`,
	)
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		configuredcheckout.FamilyCode,
		fakeProviderCheckoutPolicyJSON,
	)
	var existingProfiles, existingPoints int
	require.NoError(t, db.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id=$1),
 (SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE external_merchant_id=$1)`, merchant).Scan(&existingProfiles, &existingPoints))
	require.Zero(t, existingProfiles)
	require.Zero(t, existingPoints)

	const draftPath = "/merchant/onboarding-draft"
	var draft struct {
		Data struct {
			ID       model.MerchantOnboardingDraftID `json:"id"`
			Revision int64                           `json:"revision"`
			Sealed   bool                            `json:"sealed"`
		}
	}
	client.decode(client.post(draftPath, withNewCommand(merchantHeaders), nil, http.StatusOK), &draft)
	require.False(t, draft.Data.Sealed)
	selection, err := json.Marshal(map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-social-channel"})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + draftPath + "/channel", headers: withNewCommand(merchantHeaders), body: string(selection), status: http.StatusOK}), &draft)
	client.decode(client.post(draftPath+"/seal", withNewCommand(merchantHeaders), map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)

	applicationPath := "/merchant/onboarding/applications/" + draft.Data.ID.String()
	type advanceData struct {
		Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
		WaitingFor string                                         `json:"waiting_for"`
	}
	advance := func() advanceData {
		t.Helper()
		var out struct {
			Data advanceData `json:"data"`
		}
		client.decode(client.post(applicationPath+"/advance", merchantHeaders, nil, http.StatusOK), &out)
		return out.Data
	}
	initial := advance()
	require.Equal(t, "master_consent", initial.WaitingFor)
	require.NotNil(t, initial.Wizard.Master)
	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(reference.ContractingSubjectID.UUID())
	signerHeaders := onboardingWorkspaceHeaders(signer, merchant, scope)
	accept := func(path string, document merchantparticipationuc.OnboardingWizardDocument) {
		t.Helper()
		pdf := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/agreements/" + document.ID.String() + "/document", headers: merchantHeaders, status: http.StatusOK})
		require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
		require.Equal(t, document.Digest, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
		client.post(path+document.ID.String()+"/accept", withNewCommand(signerHeaders), map[string]any{"accepted": true, "template_id": document.TemplateID, "template_version": document.TemplateVersion, "document_sha256": document.Digest}, http.StatusOK)
	}
	accept("/merchant/master-agreements/", *initial.Wizard.Master)

	// Genuine master consent is sufficient to produce a singleton Annex.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	// Read only: no additional browser Advance or implicit acceptance.
	readWizard := func() merchantparticipationuc.OnboardingWizardStatus {
		t.Helper()
		var out struct {
			Data merchantparticipationuc.OnboardingWizardStatus
		}
		response := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/onboarding/status?draft_id=" + draft.Data.ID.String(), headers: merchantHeaders, status: http.StatusOK})
		client.decode(response, &out)
		return out.Data
	}
	issued := readWizard()
	require.Len(t, issued.Points, 1)
	point := issued.Points[0].ID
	require.Len(t, issued.Points[0].Annexes, 1)
	accept("/merchant/point-annexes/", issued.Points[0].Annexes[0])
	// An authoritative NOT_READY result from the FC read-only dependency.
	// This is a real domain failure, not a fabricated review or consent.
	healthy := app.External.CheckoutPaymentClient
	app.External.CheckoutPaymentClient = pointCheckoutFCFixture{Client: healthy, read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		return model.SettlementDestinationReference{}, cerr.Conflict(checkoutpayment.ErrSettlementDestinationNotReady)
	}}
	if err := app.ProcessMerchantOnboardingContinuations(ctx); err != nil {
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	}
	state := readWizard()
	require.NotNil(t, state.Review)
	require.Equal(t, model.RequiredOnboardingReviewStatus, state.Review.Status)
	require.Equal(t, "point_activation_pending", state.Review.Stage)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, state.Points[0].Status)
	// Allow prior infra lease backoff to elapse, then run the worker while the
	// application is still held. The buggy implementation completes the row.
	clk.Time = clk.Time.Add(11 * time.Second)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	var consentsBefore int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE merchant_profile_id=$1`, state.Profile.ID).Scan(&consentsBefore))
	require.Equal(t, 2, consentsBefore)
	var queuedBefore int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE completed_at IS NULL AND disposition IN ('ready','waiting_prerequisites') AND next_attempt_at <= $1`, clk.Now()).Scan(&queuedBefore))
	require.Zero(t, queuedBefore, "a held application must not hot-loop")
	// Admin approves retry through actual HTTP and never signs for merchant.
	body := map[string]any{"external_merchant_id": merchant, "expected_review_revision": state.Review.Revision, "action": action, "reason": "FC corrected verified destination"}
	reviewPath := "/admin/merchant/onboarding-applications/" + draft.Data.ID.String() + "/review"
	command := withNewCommand(adminHeaders)
	client.post(reviewPath, command, body, http.StatusOK)
	client.post(reviewPath, command, body, http.StatusOK)
	var queuedAfter int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE completed_at IS NULL AND disposition IN ('ready','waiting_prerequisites') AND next_attempt_at <= $1`, clk.Now()).Scan(&queuedAfter))
	if action == "reject" {
		require.Zero(t, queuedAfter, "reject cannot wake financial or agreement activation")
	} else {
		require.Positive(t, queuedAfter, "approve/retry must enqueue immediately in its transaction")
	}
	app.External.CheckoutPaymentClient = healthy
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	var active, links, consentsAfter int
	require.NoError(t, db.QueryRow(ctx, `SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'),(SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1),(SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE merchant_profile_id=$2)`, point, state.Profile.ID).Scan(&active, &links, &consentsAfter))
	if action == "reject" {
		require.Zero(t, active)
	} else {
		require.Equal(t, 1, active, "admin retry must wake persisted merchant consent without browser Advance")
	}
	require.Zero(t, links)
	require.Equal(t, consentsBefore, consentsAfter)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	final := readWizard()
	require.NotNil(t, final.Review)
	if action == "reject" {
		require.False(t, final.OnboardingComplete)
		require.Equal(t, model.RejectedOnboardingReviewStatus, final.Review.Status)
	} else {
		require.True(t, final.OnboardingComplete)
		require.Equal(t, model.ResolvedOnboardingReviewStatus, final.Review.Status)
	}
}
