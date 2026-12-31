//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// TestE2E_FreshPointFirstPurchaseWithMultiplePlans starts with no BNPL merchant
// business objects. All onboarding, plan selection, legal consent, publication
// and purchase commands use the actual HTTP Resource. Platform and buyer
// fixtures execute governed commands; SQL is used only to read assertions.
// Merchant/FC/notification are the configured external fake providers.
func TestE2E_FreshPointFirstPurchaseWithMultiplePlans(t *testing.T) {
	freshPointFirstPurchaseWithMultiplePlans(t, false, false)
}

func TestE2E_FreshMixedMerchantTwoSocialPoints(t *testing.T) {
	freshPointFirstPurchaseWithMultiplePlans(t, true, false)
}

func TestE2E_OnboardingAcceptedAnnexScheduledReadinessGRPC(t *testing.T) {
	freshPointFirstPurchaseWithMultiplePlans(t, false, true)
}

func freshPointFirstPurchaseWithMultiplePlans(t *testing.T, mixed, scheduledReadiness bool) {
	t.Helper()
	root, err := repositoryRoot()
	require.NoError(t, err)
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true, func(cfg *config.Config) {
		if mixed {
			cfg.External.Merchant.Fake.FixturesFile = filepath.Join(
				root,
				"test",
				"e2e",
				"testdata",
				"fake_providers",
				"merchants-mixed.yaml",
			)
		}
		cfg.Usecases.MerchantSettlement.FinancialCoreFeeEnabled = true
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sandbox_payment"
	})
	fc, ok := app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	financialObserver := &pointConfirmationRPCObserver{Client: fc, BusinessSettlementClient: fc}
	app.External.CheckoutPaymentClient = financialObserver
	app.UseCases, err = app.NewUseCases()
	require.NoError(t, err)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	manager := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant, permission.MerchantPaymentLinksManageMerchant, permission.ContractsReadMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantHeaders := onboardingWorkspaceHeaders(manager, merchant, scope)
	admin := localFakeProviderActor(permission.AgreementsManageAny, permission.FinancingPlansManageAny)
	adminHeaders := onboardingCommand(admin)

	for _, typ := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		var template struct {
			Data struct {
				ID model.AgreementTemplateID `json:"id"`
			}
		}
		code := "fresh_purchase_" + string(typ)
		client.decode(client.post("/admin/agreement-templates", withNewCommand(adminHeaders), map[string]any{"code": code, "agreement_type": typ, "name": code}, http.StatusCreated), &template)
		path := "/admin/agreement-templates/" + template.Data.ID.String()
		var version struct {
			Data struct {
				Version int `json:"version"`
			}
		}
		client.decode(client.post(path+"/versions", withNewCommand(adminHeaders), map[string]any{"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>شرایط پذیرنده</h1><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
		client.post(fmt.Sprintf("%s/versions/%d/publish", path, version.Data.Version), withNewCommand(adminHeaders), nil, http.StatusOK)
		client.post(path+"/activate", withNewCommand(adminHeaders), map[string]any{"version": version.Data.Version}, http.StatusOK)
	}

	// Add a second explicit, requestable published product by its real API.
	var extraPlan struct {
		Data struct {
			ID model.FinancingPlanID `json:"id"`
		}
	}
	client.decode(client.post("/admin/financing-plans", withNewCommand(adminHeaders), map[string]any{"code": "fresh_purchase_alternate", "name": "Alternate synthetic plan", "credit_kind": model.PayInInstallmentsCreditKind, "catalog_visible": true, "catalog_requestable": true}, http.StatusCreated), &extraPlan)
	planPath := "/admin/financing-plans/" + extraPlan.Data.ID.String()
	var extraVersion struct {
		Data struct {
			ID model.FinancingPlanVersionID `json:"id"`
		}
	}
	client.decode(client.post(planPath+"/versions", withNewCommand(adminHeaders), map[string]any{"installment_count": 3, "initial_payment_required": true}, http.StatusCreated), &extraVersion)
	versionPath := planPath + "/versions/" + extraVersion.Data.ID.String()
	client.post(versionPath+"/publish", withNewCommand(adminHeaders), nil, http.StatusOK)
	client.post(versionPath+"/activate", withNewCommand(adminHeaders), nil, http.StatusOK)

	seedAnnexProvisioningPolicy(t, ctx, app)
	// Platform defaults are established before any Merchant draft exists.
	seedAnnexPolicy(t, ctx, app, "global", "*", merchantcommission.FamilyCode, `{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`)
	seedAnnexPolicy(t, ctx, app, "global", "*", merchantsettlement.FamilyCode, `{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`)
	alternateCondition := json.RawMessage(`{"field":"financing_plan_code","operator":"eq","value":"fresh_purchase_alternate"}`)
	seedAnnexPolicyWithCondition(t, ctx, app, "global", "*", merchantcommission.FamilyCode, `{"default_rate_bps":251,"channel_rates":{},"currency":"IRR"}`, alternateCondition, 10)
	seedAnnexPolicyWithCondition(t, ctx, app, "global", "*", merchantsettlement.FamilyCode, `{"installments":[{"month_offset":1,"day_of_month":7,"share_bps":5000},{"month_offset":2,"day_of_month":7,"share_bps":5000}],"business_day_adjustment":"none"}`, alternateCondition, 10)
	seedAnnexPolicy(t, ctx, app, "global", "*", configuredcheckout.FamilyCode, strings.Replace(fakeProviderCheckoutPolicyJSON, `["pay_in_4_upfront"]`, `["pay_in_4_upfront","fresh_purchase_alternate"]`, 1))
	// Distinct priorities and the family's implicit credit_kind predicate allow both
	// policies to coexist without conflicts. The monthly catalog entry is added later.
	makeFakeProviderPolicy(t, app, localFakeProviderActor(), localFakeProviderActor(), configuredcheckout.FamilyCode, "global", "*", commercialCheckoutPolicyJSON(t, model.PayNextMonthCreditKind, []string{"fresh_purchase_monthly"}))
	var existingProfiles, existingPoints int
	require.NoError(t, db.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id=$1),
 (SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE external_merchant_id=$1)`, merchant).Scan(&existingProfiles, &existingPoints))
	require.Zero(t, existingProfiles)
	require.Zero(t, existingPoints)

	if mixed {
		references, refErr := app.External.MerchantReferenceClient.ListMerchantOutlets(ctx, merchant, 0, "")
		require.NoError(t, refErr)
		require.Len(t, references.Outlets, 3)
		for _, outlet := range references.Outlets {
			observed, refErr := app.External.MerchantReferenceClient.GetOutlet(ctx, merchant, outlet.OutletID)
			require.NoError(t, refErr)
			require.Equal(t, outlet, observed)
		}
	}

	const draftPath = "/merchant/onboarding/draft"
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
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(merchantHeaders), body: string(selection), status: http.StatusOK}), &draft)
	client.decode(client.post(draftPath+"/seal", withNewCommand(merchantHeaders), map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)

	applicationPath := "/merchant/onboarding/applications/" + draft.Data.ID.String()
	type availablePlan struct {
		PlanID        model.FinancingPlanID        `json:"financing_plan_id"`
		PlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id"`
		Code          string                       `json:"code"`
	}
	type advanceData struct {
		Wizard         wireOnboardingStatus `json:"onboarding_status"`
		WaitingFor     string               `json:"waiting_for"`
		AvailablePlans []availablePlan      `json:"available_plans"`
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
	accept := func(path string, document wireOnboardingDocument) {
		t.Helper()
		pdf := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/agreements/" + document.ID.String() + "/document", headers: merchantHeaders, status: http.StatusOK})
		require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
		require.Equal(t, document.Digest, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
		client.post(path+document.ID.String()+"/accept", withNewCommand(signerHeaders), map[string]any{"accepted": true, "template_id": document.TemplateID, "template_version": document.TemplateVersion, "document_sha256": document.Digest}, http.StatusOK)
	}
	accept("/merchant/master-agreements/", *initial.Wizard.Master)

	// The committed consent drives the real worker without a Merchant request.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))

	pick := advance()
	require.Equal(t, "plan_selection", pick.WaitingFor)
	require.Len(t, pick.AvailablePlans, 2)
	require.Len(t, pick.Wizard.Points, 1)
	point := pick.Wizard.Points[0].ID
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, pick.Wizard.Points[0].Status)
	require.NotNil(t, pick.Wizard.Profile)
	profile := pick.Wizard.Profile.ID
	require.Empty(t, pick.Wizard.Points[0].Eligibility)
	var primary availablePlan
	for _, p := range pick.AvailablePlans {
		if p.Code == "pay_in_4_upfront" {
			primary = p
		}
	}
	require.False(t, primary.PlanID.IsZero())
	require.False(t, primary.PlanVersionID.IsZero())
	client.post(applicationPath+"/financing-plans", withNewCommand(merchantHeaders), map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{model.FinancingPlanVersionID(uuid.New())}}, http.StatusConflict)

	chooseHeaders := withNewCommand(merchantHeaders)
	choose := map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{primary.PlanVersionID, extraVersion.Data.ID}}
	selectionResponse := client.post(applicationPath+"/financing-plans", chooseHeaders, choose, http.StatusOK)
	var selected struct {
		Data struct {
			Selected []struct {
				PlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id"`
				Status        model.EligibilityStatus      `json:"status"`
				Revision      int64                        `json:"revision"`
			} `json:"selected"`
		} `json:"data"`
	}
	client.decode(selectionResponse, &selected)
	require.Len(t, selected.Data.Selected, 2)
	for _, selectedPlan := range selected.Data.Selected {
		require.Equal(t, model.ApprovedEligibilityStatus, selectedPlan.Status)
		require.EqualValues(t, 1, selectedPlan.Revision)
	}
	replay := client.post(applicationPath+"/financing-plans", chooseHeaders, choose, http.StatusOK)
	var replayed struct {
		Data json.RawMessage `json:"data"`
	}
	var firstSelection struct {
		Data json.RawMessage `json:"data"`
	}
	client.decode(selectionResponse, &firstSelection)
	client.decode(replay, &replayed)
	require.JSONEq(t, string(firstSelection.Data), string(replayed.Data))
	issued := advance()
	require.Equal(t, "annex_consent", issued.WaitingFor)
	require.Len(t, issued.Wizard.Points[0].Annexes, 2)
	documents := issued.Wizard.Points[0].Annexes
	require.NotEqual(t, documents[0].ID, documents[1].ID)
	require.NotNil(t, documents[0].PlanVersionID)
	require.NotNil(t, documents[1].PlanVersionID)
	require.NotEqual(t, *documents[0].PlanVersionID, *documents[1].PlanVersionID)
	accept("/merchant/acceptance-point-annexes/", documents[0])
	// An unsigned governed choice may be withdrawn before consent. After
	// acceptance, omitting that signed plan must conflict without withdrawal.
	client.post(applicationPath+"/financing-plans", withNewCommand(merchantHeaders), map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{*documents[1].PlanVersionID}}, http.StatusConflict)
	partial := advance()
	require.Equal(t, "annex_consent", partial.WaitingFor)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, partial.Wizard.Points[0].Status)
	accept("/merchant/acceptance-point-annexes/", documents[1])
	if scheduledReadiness {
		assertScheduledOnboardingReadiness(
			t,
			ctx,
			app,
			db,
			financialObserver,
			merchant,
			point,
			documents[1].ID,
		)
		return
	}
	// Simulate closing the browser immediately. Use the actual registered job
	// entrypoint without authentication or any further Advance request.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	// The base Point row is immutable; its current status is the latest
	// append-only lifecycle event (the same authoritative projection as the API).
	var durablePointStatus model.MerchantAcceptancePointStatus
	require.NoError(t, db.QueryRow(ctx, `SELECT COALESCE(
        (SELECT to_status FROM bnpl.merchant_acceptance_point_lifecycle
         WHERE acceptance_point_id=$1 ORDER BY revision DESC LIMIT 1),
        (SELECT status FROM bnpl.merchant_acceptance_points WHERE id=$1))`, point).Scan(&durablePointStatus))
	require.Equal(t, model.ActiveAcceptancePointStatus, durablePointStatus)
	var linksBeforePublication int
	require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1", point).Scan(&linksBeforePublication))
	require.Zero(t, linksBeforePublication, "worker must not publish a payment link")
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx), "replaying the worker is safe")
	var activationEvents int
	require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'", point).Scan(&activationEvents))
	require.Equal(t, 1, activationEvents, "worker replay must not duplicate activation")
	activated := advance()
	require.Equal(t, "complete", activated.WaitingFor)
	require.True(t, activated.Wizard.OnboardingComplete)
	require.NotContains(t, activated.Wizard.CompletedStages, "payment_link_published")
	require.Equal(t, model.ActiveAcceptancePointStatus, activated.Wizard.Points[0].Status)
	require.Len(t, activated.Wizard.PublicationReadyPlans, 2)
	for _, document := range activated.Wizard.Points[0].Annexes {
		require.True(t, document.Effective)
	}

	// The real agreement repository must never choose an arbitrary head for
	// the older non-public shadow checkout when two plans are governed.
	err = app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementsQ := agreementrp.New().Tx(tx)
			scope := model.Agreement{AgreementType: model.AcceptancePointCommercialAnnexAgreementType, MerchantProfileID: &profile, AcceptancePointID: &point}
			_, err := agreementsQ.FindGoverningHead(ctx, scope)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
			for _, pair := range []availablePlan{primary, {PlanID: extraPlan.Data.ID, PlanVersionID: extraVersion.Data.ID}} {
				scope.AnnexPlanID = &pair.PlanID
				head, err := agreementsQ.FindGoverningHead(ctx, scope)
				if err != nil {
					return err
				}
				require.Equal(t, &pair.PlanVersionID, head.AnnexPlanVersionID)
			}
			return nil
		})
	})
	require.NoError(t, err)

	var status model.MerchantStatus
	var currencies int
	var outlets int
	require.NoError(t, db.QueryRow(ctx, `SELECT status, jsonb_array_length(currencies),(SELECT count(*) FROM bnpl.merchant_outlets WHERE merchant_profile_id=$1) FROM bnpl.merchant_profiles WHERE id=$1`, profile).Scan(&status, &currencies, &outlets))
	require.Equal(t, model.PendingReviewMerchantStatus, status)
	require.Zero(t, currencies)
	require.Zero(t, outlets)

	revision := activated.Wizard.Points[0].LifecycleRevision
	var link merchantpaymentlinkrs.CreateSuccessSchema
	client.decode(client.post("/merchant/payment-links", withNewCommand(merchantHeaders), map[string]any{"acceptance_point_id": point, "expected_activation_revision": revision}, http.StatusCreated), &link)
	require.NotEmpty(t, link.Data.PublicToken)

	// Governed buyer credit, not SQL-preactivated capacity; explicit checkout
	// policy names both same-kind products; one shared link offers both.
	var denied, deniedSelection paymentLinkAcceptanceData
	var deniedAuth map[string]string
	var deniedDecision model.DecisionID
	customer := prepareFakeProviderCheckoutBuyer(
		ctx,
		t,
		app,
		db,
		profile,
		false,
		true,
		"8b000001-0000-4000-8000-000000000001",
		"8a000001-0000-4000-8000-000000000001",
		"1000000014",
		func(buyer fakeProviderCheckoutCustomer) {
			deniedAuth = withNewCommand(authHeaders(buyer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code))
			denied = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
				method: http.MethodPost, path: "/api/v1/payment-links/" + link.Data.PublicToken + "/checkout-sessions", auth: deniedAuth,
				status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
			})
			deniedSelection = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
				method: http.MethodPut, path: "/api/v1/payment-links/checkout-sessions/" + denied.Token + "/selection", auth: deniedAuth,
				status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), denied.EvaluationGeneration),
			})
			require.NotNil(t, deniedSelection.Offer)
			require.Equal(t, "denied", string(deniedSelection.Offer.Outcome))
			require.NoError(t, db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, denied.Token).Scan(&deniedDecision))
		},
	)
	t.Run("reselect_after_credit_allocation", func(t *testing.T) {
		// The governed initial allocation above changed the actual buyer's credit.
		// GET is a read, and reselecting the same version with the newly observed
		// generation must evaluate the present state rather than replay the denial.
		deniedPath := "/api/v1/payment-links/checkout-sessions/" + denied.Token
		available := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: deniedPath, auth: deniedAuth, status: http.StatusOK})
		require.NotNil(t, available.Offer)
		require.Equal(t, "denied", string(available.Offer.Outcome))
		var availablePlanFound bool
		for _, option := range available.CreditOptions {
			if option.PlanVersionID != nil && *option.PlanVersionID == primary.PlanVersionID {
				availablePlanFound = true
				require.True(t, option.PurchaseAllowed)
			}
		}
		require.True(t, availablePlanFound)
		replayedDenial := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: deniedPath + "/selection", auth: deniedAuth, status: http.StatusOK,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), denied.EvaluationGeneration),
		})
		require.Equal(t, deniedSelection.EvaluationGeneration, replayedDenial.EvaluationGeneration)
		require.Equal(t, "denied", string(replayedDenial.Offer.Outcome))
		reselected := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: deniedPath + "/selection", auth: deniedAuth, status: http.StatusOK,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), available.EvaluationGeneration),
		})
		require.NotNil(t, reselected.Offer)
		require.Equal(t, "approved", string(reselected.Offer.Outcome), "explicit current-generation selection must not replay the denied decision")
		require.Equal(t, deniedSelection.EvaluationGeneration+1, reselected.EvaluationGeneration)
		var newDecision model.DecisionID
		var hasFinancialEffects bool
		require.NoError(t, db.QueryRow(ctx, `SELECT decision_id, contract_id IS NOT NULL OR EXISTS(SELECT 1 FROM bnpl.point_checkout_financial_confirmations f WHERE f.checkout_session_id=s.id) FROM bnpl.checkout_sessions s WHERE public_token=$1`, denied.Token).Scan(&newDecision, &hasFinancialEffects))
		require.NotEqual(t, deniedDecision, newDecision)
		require.False(t, hasFinancialEffects)
		var historicalOutcome model.DecisionOutcome
		require.NoError(t, db.QueryRow(ctx, `SELECT outcome FROM bnpl.decisions WHERE id=$1`, deniedDecision).Scan(&historicalOutcome))
		require.Equal(t, model.DeniedDecisionOutcome, historicalOutcome)
		newReplay := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: deniedPath + "/selection", auth: deniedAuth, status: http.StatusOK,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), available.EvaluationGeneration),
		})
		require.Equal(t, reselected.EvaluationGeneration, newReplay.EvaluationGeneration)
		var replayDecision model.DecisionID
		require.NoError(t, db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, denied.Token).Scan(&replayDecision))
		require.Equal(t, newDecision, replayDecision)
		callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: deniedPath + "/selection", auth: deniedAuth, status: http.StatusConflict,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), denied.EvaluationGeneration),
		})

	})

	t.Run("reselect_after_offer_expiry", func(t *testing.T) {
		// A valid two-second Decision TTL is shorter than the session lifetime.
		// Wait for the actual persisted offer deadline, not a database state edit.
		shortPolicy := strings.Replace(strings.Replace(fakeProviderCheckoutPolicyJSON, `["pay_in_4_upfront"]`, `["pay_in_4_upfront","fresh_purchase_alternate"]`, 1), `"decision_ttl_seconds":1800`, `"decision_ttl_seconds":2`, 1)
		shortAssignment := seedAnnexPolicyWithCondition(t, ctx, app, "global", "*", configuredcheckout.FamilyCode, shortPolicy, nil, 100)
		expiredAuth := withNewCommand(deniedAuth)
		expiring := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPost, path: "/api/v1/payment-links/" + link.Data.PublicToken + "/checkout-sessions", auth: expiredAuth,
			status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
		})
		expiredPath := "/api/v1/payment-links/checkout-sessions/" + expiring.Token
		shortOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: expiredPath + "/selection", auth: expiredAuth, status: http.StatusOK,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), expiring.EvaluationGeneration),
		})
		require.NotNil(t, shortOffer.Offer)
		require.Equal(t, "approved", string(shortOffer.Offer.Outcome))
		require.NotNil(t, shortOffer.Offer.OfferExpiresAt)
		var expiredDecision model.DecisionID
		require.NoError(t, db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, expiring.Token).Scan(&expiredDecision))
		require.Eventually(t, func() bool { return !app.Infrastructure.Clock.Now().UTC().Before(*shortOffer.Offer.OfferExpiresAt) }, 5*time.Second, 50*time.Millisecond)
		expiredRead := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: expiredPath, auth: expiredAuth, status: http.StatusOK})
		require.Equal(t, model.OpenCheckoutSessionStatus, expiredRead.Status)
		require.False(t, expiredRead.NewCommitmentAllowed)
		require.Equal(t, shortOffer.Offer.OfferExpiresAt, expiredRead.Offer.OfferExpiresAt)
		_, err := app.UseCases.PolicyManagement.Expire(
			ctx,
			shortAssignment.ID,
			policymanagementuc.ExpireInput{CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now().UTC(), Reason: "Restore ordinary decision TTL in isolated E2E"},
			uuid.New(),
		)
		require.NoError(t, err)
		renewed := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
			method: http.MethodPut, path: expiredPath + "/selection", auth: expiredAuth, status: http.StatusOK,
			body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), expiredRead.EvaluationGeneration),
		})
		require.NotNil(t, renewed.Offer)
		require.Equal(t, "approved", string(renewed.Offer.Outcome))
		require.Equal(t, shortOffer.EvaluationGeneration+1, renewed.EvaluationGeneration)
		require.NotNil(t, renewed.Offer.OfferExpiresAt)
		require.True(t, renewed.Offer.OfferExpiresAt.After(*shortOffer.Offer.OfferExpiresAt))
		var renewedDecision model.DecisionID
		require.NoError(t, db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, expiring.Token).Scan(&renewedDecision))
		require.NotEqual(t, expiredDecision, renewedDecision)
		var oldExpiry time.Time
		require.NoError(t, db.QueryRow(ctx, `SELECT expires_at FROM bnpl.decisions WHERE id=$1`, expiredDecision).Scan(&oldExpiry))
		require.True(t, oldExpiry.Equal(*shortOffer.Offer.OfferExpiresAt))
		t.Run("concurrent_same_plan_reevaluation", func(t *testing.T) {
			start := make(chan struct{})
			var workers sync.WaitGroup
			results := make([]*httptest.ResponseRecorder, 2)
			body := fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), renewed.EvaluationGeneration)
			for i := range results {
				workers.Go(func() {
					<-start
					req := httptest.NewRequest(http.MethodPut, expiredPath+"/selection", strings.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					for name, value := range expiredAuth {
						req.Header.Set(name, value)
					}
					res := httptest.NewRecorder()
					router.ServeHTTP(res, req)
					results[i] = res
				})
			}
			close(start)
			workers.Wait()
			var succeeded int
			for _, result := range results {
				require.Contains(t, []int{http.StatusOK, http.StatusConflict}, result.Code, result.Body.String())
				if result.Code == http.StatusOK {
					succeeded++
					var response struct {
						Data paymentLinkAcceptanceData `json:"data"`
					}
					require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
					require.Equal(t, renewed.EvaluationGeneration+1, response.Data.EvaluationGeneration)
				}
			}
			require.Positive(t, succeeded)
			var generation, decisions int
			var bound model.DecisionID
			require.NoError(t, db.QueryRow(ctx, `SELECT s.evaluation_generation,s.decision_id,(SELECT count(*) FROM bnpl.checkout_point_decision_sources d WHERE d.checkout_session_id=s.id) FROM bnpl.checkout_sessions s WHERE s.public_token=$1`, expiring.Token).Scan(&generation, &bound, &decisions))
			require.Equal(t, renewed.EvaluationGeneration+1, generation)
			require.Equal(t, 3, decisions, "initial, renewed and one concurrent selection only")
			require.NotEqual(t, renewedDecision, bound)
		})
	})
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	creationKey := uuid.NewString()
	auth[header.IdempotencyKey] = creationKey
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR","description":"سفارش آزمایشی اول"}`})
	require.NotEmpty(t, created.Token)
	require.Equal(t, "سفارش آزمایشی اول", created.Description)
	// Independent HTTP requests race two different exact choices at one
	// generation. The lock must admit one choice, not two successful choices
	// based on the same observation. Neither request creates a Contract.
	raceAuth := withNewCommand(auth)
	raceSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: raceAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	racePath := base + "checkout-sessions/" + raceSession.Token
	begin := make(chan struct{})
	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 2)
	for i, planVersion := range []model.FinancingPlanVersionID{primary.PlanVersionID, extraVersion.Data.ID} {
		wg.Go(func() {
			<-begin
			request := httptest.NewRequest(http.MethodPut, racePath+"/selection", strings.NewReader(fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, planVersion.String(), raceSession.EvaluationGeneration)))
			request.Header.Set("Content-Type", "application/json")
			for name, value := range raceAuth {
				request.Header.Set(name, value)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			responses[i] = response
		})
	}
	close(begin)
	wg.Wait()
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, []int{responses[0].Code, responses[1].Code}, "first selection consumes the observed generation")
	var boundGeneration, decisions int
	var hasContract bool
	require.NoError(t, db.QueryRow(ctx, `SELECT s.evaluation_generation, (SELECT count(*) FROM bnpl.checkout_point_decision_sources d WHERE d.checkout_session_id=s.id),s.contract_id IS NOT NULL FROM bnpl.checkout_sessions s WHERE s.public_token=$1`, raceSession.Token).Scan(&boundGeneration, &decisions, &hasContract))
	require.Equal(t, raceSession.EvaluationGeneration+1, boundGeneration)
	require.Equal(t, 1, decisions)
	require.False(t, hasContract)

	path := base + "checkout-sessions/" + created.Token
	preview := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.Len(t, preview.CreditOptions, 2)
	versions := map[model.FinancingPlanVersionID]bool{}
	for _, option := range preview.CreditOptions {
		require.NotNil(t, option.PlanVersionID)
		require.Equal(t, model.PayInInstallmentsCreditKind, option.CreditKind)
		versions[*option.PlanVersionID] = option.Available
	}
	require.True(t, versions[primary.PlanVersionID])
	require.True(t, versions[extraVersion.Data.ID])
	var beforeDecision bool
	require.NoError(t, db.QueryRow(ctx, `SELECT decision_id IS NOT NULL OR contract_id IS NOT NULL FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&beforeDecision))
	require.False(t, beforeDecision, "viewing two options creates no Decision or Contract")
	offered := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), created.EvaluationGeneration)})
	require.NotNil(t, offered.Offer)
	require.Equal(t, "approved", string(offered.Offer.Outcome), "%+v", offered.Offer.Reason)

	// A new applicable commercial policy must not make the historical offer
	// look currently committable. The healthy sibling remains selectable.
	var frozenDecision model.DecisionID
	require.NoError(t, db.QueryRow(ctx, `SELECT decision_id FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&frozenDecision))
	changedTerms := seedAnnexPolicyWithCondition(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantcommission.FamilyCode,
		`{"default_rate_bps":999,"channel_rates":{},"currency":"IRR"}`,
		json.RawMessage(`{"field":"financing_plan_code","operator":"eq","value":"pay_in_4_upfront"}`),
		100,
	)
	changed := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.NotNil(t, changed.Offer)
	require.Equal(t, "approved", string(changed.Offer.Outcome))
	require.False(t, changed.NewCommitmentAllowed)
	require.Len(t, changed.CreditOptions, 2)
	for _, option := range changed.CreditOptions {
		require.NotNil(t, option.PlanVersionID)
		require.Equal(t, *option.PlanVersionID == extraVersion.Data.ID, option.PurchaseAllowed)
	}
	var currentDecision model.DecisionID
	require.NoError(t, db.QueryRow(ctx, `SELECT decision_id, contract_id IS NOT NULL FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&currentDecision, &hasContract))
	require.Equal(t, frozenDecision, currentDecision)
	require.False(t, hasContract)
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		auth,
		path,
		offered.EvaluationGeneration,
		http.StatusConflict,
		cerr.CodeConflict,
	)
	_, err = app.UseCases.PolicyManagement.Expire(
		ctx,
		changedTerms.ID,
		policymanagementuc.ExpireInput{CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now().UTC(), Reason: "Restore accepted terms in isolated E2E"},
		uuid.New(),
	)
	require.NoError(t, err)
	restoredTerms := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.True(t, restoredTerms.NewCommitmentAllowed)

	// A changed settlement schedule has the same consent fence as commission.
	changedSchedule := seedAnnexPolicyWithCondition(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":2,"day_of_month":15,"share_bps":10000}],"business_day_adjustment":"none"}`,
		json.RawMessage(`{"field":"financing_plan_code","operator":"eq","value":"pay_in_4_upfront"}`),
		100,
	)
	changed = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.False(t, changed.NewCommitmentAllowed)
	require.NotNil(t, changed.Offer)
	require.Equal(t, "approved", string(changed.Offer.Outcome))
	require.Len(t, changed.CreditOptions, 2)
	for _, option := range changed.CreditOptions {
		require.NotNil(t, option.PlanVersionID)
		require.Equal(t, *option.PlanVersionID == extraVersion.Data.ID, option.PurchaseAllowed)
	}
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		auth,
		path,
		offered.EvaluationGeneration,
		http.StatusConflict,
		cerr.CodeConflict,
	)
	_, err = app.UseCases.PolicyManagement.Expire(
		ctx,
		changedSchedule.ID,
		policymanagementuc.ExpireInput{CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now().UTC(), Reason: "Restore accepted settlement schedule in isolated E2E"},
		uuid.New(),
	)
	require.NoError(t, err)
	restoredTerms = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.True(t, restoredTerms.NewCommitmentAllowed)

	// Tightening the governed purchase ceiling below the frozen amount cannot
	// authorize the old offer. Both plan previews must be currently unavailable.
	lowerCeiling := seedAnnexPolicyWithCondition(
		t,
		ctx,
		app,
		"global",
		"*",
		"merchant_provisioning",
		`{"max_amount_minor":5000000,"max_tenure_months":12,"enable_installments":true,"enable_monthly":true}`,
		nil,
		100,
	)
	changed = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.False(t, changed.NewCommitmentAllowed)
	require.NotNil(t, changed.Offer)
	for _, option := range changed.CreditOptions {
		require.False(t, option.PurchaseAllowed)
	}
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		auth,
		path,
		offered.EvaluationGeneration,
		http.StatusConflict,
		cerr.CodeConflict,
	)
	_, err = app.UseCases.PolicyManagement.Expire(
		ctx,
		lowerCeiling.ID,
		policymanagementuc.ExpireInput{CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now().UTC(), Reason: "Restore accepted ceiling in isolated E2E"},
		uuid.New(),
	)
	require.NoError(t, err)
	// A real authoritative destination read may change after GET. Neither an
	// unchanged public Offer nor the old destination can authorize commitment.
	changedDestination, err := fc.ReadSettlementDestination(ctx, merchant)
	require.NoError(t, err)
	changedDestination.Version++
	changedDestination.ObservedAt = app.Infrastructure.Clock.Now().UTC()
	financialObserver.destination.Store(&changedDestination)
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		auth,
		path,
		offered.EvaluationGeneration,
		http.StatusConflict,
		cerr.CodeConflict,
	)
	financialObserver.destination.Store(nil)

	// The financial request has performed its external readiness observation,
	// but has not acquired the final database fence. A concurrently committed
	// policy change must win, without creating any financial record.
	beforeRace := observePointConfirmationEffects(t, ctx, db)
	beforeRaceWrites := financialObserver.writes.Load()
	releaseRace, raceResponse := startPointConfirmationAtObservation(
		t,
		ctx,
		router,
		financialObserver,
		withNewCommand(auth),
		path,
		offered.EvaluationGeneration,
	)
	racePolicy := seedAnnexPolicyWithCondition(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantcommission.FamilyCode,
		`{"default_rate_bps":777,"channel_rates":{},"currency":"IRR"}`,
		json.RawMessage(`{"field":"financing_plan_code","operator":"eq","value":"pay_in_4_upfront"}`),
		100,
	)
	raceResult := finishPointConfirmationRace(t, ctx, releaseRace, raceResponse)
	require.Equal(t, http.StatusConflict, raceResult.Code, raceResult.Body.String())
	require.Equal(t, beforeRace, observePointConfirmationEffects(t, ctx, db))
	require.Equal(t, beforeRaceWrites, financialObserver.writes.Load())
	_, err = app.UseCases.PolicyManagement.Expire(
		ctx,
		racePolicy.ID,
		policymanagementuc.ExpireInput{CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now().UTC(), Reason: "Restore commercial policy after fenced race"},
		uuid.New(),
	)
	require.NoError(t, err)

	// This independently approved Offer initially fits the entire credit
	// limit. The first real successful purchase will reduce the same owner's
	// available credit, so Confirm must recheck rather than trust this Offer.
	creditRaceAuth := withNewCommand(auth)
	creditRaceSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: creditRaceAuth, status: http.StatusCreated, body: `{"requested_amount_minor":90000000,"currency":"IRR"}`})
	creditRacePath := base + "checkout-sessions/" + creditRaceSession.Token
	creditRaceOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: creditRacePath + "/selection", auth: creditRaceAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), creditRaceSession.EvaluationGeneration)})
	require.NotNil(t, creditRaceOffer.Offer)
	require.Equal(t, "approved", string(creditRaceOffer.Offer.Outcome))

	// A separate publication is revoked after the external readiness read.
	// The original publication must remain valid for the same Point.
	var retiringLink merchantpaymentlinkrs.CreateSuccessSchema
	client.decode(client.post("/merchant/payment-links", withNewCommand(merchantHeaders), map[string]any{"acceptance_point_id": point, "expected_activation_revision": revision}, http.StatusCreated), &retiringLink)
	require.NotEqual(t, link.Data.LinkID, retiringLink.Data.LinkID)
	retiringAuth := withNewCommand(auth)
	retiringSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + retiringLink.Data.PublicToken + "/checkout-sessions", auth: retiringAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	retiringPath := base + "checkout-sessions/" + retiringSession.Token
	retiringOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: retiringPath + "/selection", auth: retiringAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), retiringSession.EvaluationGeneration)})
	require.NotNil(t, retiringOffer.Offer)
	require.Equal(t, "approved", string(retiringOffer.Offer.Outcome))
	beforeRevoke := observePointConfirmationEffects(t, ctx, db)
	beforeRevokeWrites := financialObserver.writes.Load()
	releaseRevoke, revokeResponse := startPointConfirmationAtObservation(t, ctx, router, financialObserver, withNewCommand(retiringAuth), retiringPath, retiringOffer.EvaluationGeneration)
	client.post("/merchant/payment-links/"+retiringLink.Data.LinkID.String()+"/revoke", withNewCommand(merchantHeaders), nil, http.StatusOK)
	revokedResult := finishPointConfirmationRace(t, ctx, releaseRevoke, revokeResponse)
	require.Equal(t, beforeRevoke, observePointConfirmationEffects(t, ctx, db))
	require.Equal(t, beforeRevokeWrites, financialObserver.writes.Load())
	require.Equal(t, http.StatusConflict, revokedResult.Code, revokedResult.Body.String())
	require.Contains(t, revokedResult.Body.String(), `"code":"CONFLICT"`)
	callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: base + link.Data.PublicToken, status: http.StatusOK})

	// Two distinct initial commands start from the same selected Offer.
	// Commit the second command while the first is between observation and Tx.
	beforeDoubleConfirm := observePointConfirmationEffects(t, ctx, db)
	beforeDoubleWrites := financialObserver.writes.Load()
	releaseDouble, doubleResponse := startPointConfirmationAtObservation(t, ctx, router, financialObserver, withNewCommand(auth), path, offered.EvaluationGeneration)
	auth[header.IdempotencyKey] = uuid.NewString()
	confirmed := confirmFakeProviderCheckout(t, router, db, auth, created.Token, path, offered.EvaluationGeneration)
	afterWinner := observePointConfirmationEffects(t, ctx, db)
	afterWinnerWrites := financialObserver.writes.Load()
	require.Equal(t, beforeDoubleConfirm.Contracts+1, afterWinner.Contracts)
	require.Equal(t, beforeDoubleConfirm.Attempts+1, afterWinner.Attempts)
	require.Equal(t, beforeDoubleConfirm.PointConfirmations+1, afterWinner.PointConfirmations)
	require.Greater(t, afterWinnerWrites, beforeDoubleWrites)
	doubleResult := finishPointConfirmationRace(t, ctx, releaseDouble, doubleResponse)
	require.Equal(t, afterWinner, observePointConfirmationEffects(t, ctx, db), "losing confirmer must not create financial state")
	require.Equal(t, afterWinnerWrites, financialObserver.writes.Load(), "losing confirmer must not submit another financial RPC")
	require.Equal(t, http.StatusConflict, doubleResult.Code, doubleResult.Body.String())
	require.Contains(t, doubleResult.Body.String(), `"code":"CONFLICT"`)
	require.True(t, confirmed.PaymentRequired)
	require.NotEmpty(t, confirmed.RedirectURL)
	// No current-generation selection may replace the commercially admitted
	// contract; the exact predecessor request remains an immutable replay.
	callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusForbidden,
		body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), offered.EvaluationGeneration),
	})

	var contract model.ContractID
	var paymentIntent string
	var actualPlan model.FinancingPlanVersionID
	var actualAnnex model.AgreementID
	var actualPoint model.MerchantAcceptancePointID
	var destination model.ExternalSettlementDestinationID
	var destinationVersion int64
	require.NoError(t, db.QueryRow(ctx, `
SELECT c.id,p.financial_payment_intent_id,c.financing_plan_version_id,c.agreement_id,s.merchant_acceptance_point_id,s.settlement_destination_id,s.settlement_destination_version
FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id
JOIN bnpl.payment_attempts p ON p.contract_id=c.id WHERE s.public_token=$1`, created.Token).Scan(&contract, &paymentIntent, &actualPlan, &actualAnnex, &actualPoint, &destination, &destinationVersion))
	require.Equal(t, primary.PlanVersionID, actualPlan)
	for _, document := range documents {
		if *document.PlanVersionID == primary.PlanVersionID {
			require.Equal(t, document.ID, actualAnnex)
		}
	}
	require.Equal(t, point, actualPoint)
	require.False(t, destination.IsZero())
	require.Positive(t, destinationVersion)
	var quoteFamilyCount int
	var commissionFamily, settlementFamily string
	require.NoError(t, db.QueryRow(ctx, `SELECT jsonb_array_length(selection_evidence),selection_evidence #>> '{0,family}',selection_evidence #>> '{1,family}' FROM bnpl.merchant_commission_quotes WHERE contract_id=$1`, contract).Scan(&quoteFamilyCount, &commissionFamily, &settlementFamily))
	require.Equal(t, 2, quoteFamilyCount)
	require.Equal(t, "merchant_commission", commissionFamily)
	require.Equal(t, "merchant_settlement", settlementFamily)
	var purchaseLimitEvidence bool
	require.NoError(t, db.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM bnpl.contracts c JOIN bnpl.decision_reasons r ON r.decision_id=c.decision_id
CROSS JOIN LATERAL jsonb_array_elements(r.evidence->'policies') policy
WHERE c.id=$1 AND policy->>'family'='merchant_provisioning' AND jsonb_array_length(policy->'selected')=1)`, contract).Scan(&purchaseLimitEvidence))
	require.True(t, purchaseLimitEvidence, "current Point purchase ceiling provenance stays on the decision")
	registry, err := app.RegisterConsumers()
	require.NoError(t, err)
	topic := app.Config.PaymentResultsTopic()
	publisher := fakeProviderPaymentPublisher(func(publishCtx context.Context, destination string, msg messaging.Message) error {
		require.Equal(t, topic, destination)
		return registry.Handle(publishCtx, msg)
	})
	require.NoError(t, fc.SetCheckoutOutcome(paymentIntent, checkoutpayment.SucceededPaymentStatus))
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, paymentIntent))
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, paymentIntent))
	finished := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.Equal(t, model.CompletedCheckoutSessionStatus, finished.Status)
	require.NotNil(t, finished.Receipt)
	require.Equal(t, contract, finished.Receipt.ID)
	require.Equal(t, primary.PlanVersionID, finished.Receipt.PlanVersionID)
	require.NotNil(t, finished.Receipt.UpfrontReceivedMinor)
	require.Positive(t, *finished.Receipt.UpfrontReceivedMinor)

	var contractStatus model.ContractStatus
	var entitlement *string
	var attemptCount int
	require.NoError(t, db.QueryRow(ctx, `SELECT status,financial_merchant_entitlement_id,(SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1) FROM bnpl.contracts WHERE id=$1`, contract).Scan(&contractStatus, &entitlement, &attemptCount))
	require.Equal(t, model.ActiveContractStatus, contractStatus)
	require.NotNil(t, entitlement)
	require.NotEmpty(t, *entitlement)
	require.Equal(t, 1, attemptCount)
	creditChanged := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: creditRacePath, auth: creditRaceAuth, status: http.StatusOK})
	require.False(t, creditChanged.NewCommitmentAllowed)
	require.NotNil(t, creditChanged.Offer)
	require.Equal(t, "approved", string(creditChanged.Offer.Outcome), "old approval is historical evidence")
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		creditRaceAuth,
		creditRacePath,
		creditRaceOffer.EvaluationGeneration,
		http.StatusConflict,
		cerr.CodeConflict,
	)

	// A different authenticated customer uses the SAME link and even the same
	// idempotency key. Governed allocation gives this buyer independent credit.
	otherBuyer := prepareFakeProviderCheckoutBuyer(ctx, t, app, db, profile, false, false, "8b000001-0000-4000-8000-000000000002", "8a000001-0000-4000-8000-000000000002", "1000000028")
	otherAuth := authHeaders(otherBuyer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	otherAuth[header.IdempotencyKey] = creationKey
	otherSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: otherAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR","description":"سفارش دوم"}`})
	require.NotEmpty(t, otherSession.Token)
	require.NotEqual(t, created.Token, otherSession.Token)
	// The other customer cannot consume or read the first buyer's checkout.
	callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: otherAuth, status: http.StatusNotFound})
	otherPath := base + "checkout-sessions/" + otherSession.Token
	firstChoice := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: otherPath + "/selection", auth: otherAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), otherSession.EvaluationGeneration)})
	otherOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: otherPath + "/selection", auth: otherAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, extraVersion.Data.ID.String(), firstChoice.EvaluationGeneration)})
	require.NotNil(t, otherOffer.Offer)
	require.Equal(t, firstChoice.EvaluationGeneration+1, otherOffer.EvaluationGeneration)
	require.Equal(t, "approved", string(otherOffer.Offer.Outcome))

	var otherPlan model.FinancingPlanVersionID
	var otherAnnex model.AgreementID
	require.NoError(t, db.QueryRow(ctx, `SELECT a.financing_plan_version_id,a.agreement_id FROM bnpl.checkout_sessions s JOIN bnpl.checkout_decision_allocations a ON a.decision_id=s.decision_id WHERE s.public_token=$1`, otherSession.Token).Scan(&otherPlan, &otherAnnex))
	require.Equal(t, extraVersion.Data.ID, otherPlan)
	require.NotEqual(t, actualAnnex, otherAnnex)
	// A fresh command pauses only the first stable plan. The selected alternate
	// remains available through the same link and retains its signed terms.
	planControlPath := "/merchant/acceptance-points/" + point.String() + "/financing-plans/" + primary.PlanID.String() + "/lifecycle"
	client.post(planControlPath, withNewCommand(merchantHeaders), map[string]any{"expected_revision": 0, "blocked": true, "reason": "Synthetic independent pause"}, http.StatusOK)
	readWizard := func() wireOnboardingStatus {
		t.Helper()
		var response struct {
			Data wireOnboardingStatus `json:"data"`
		}
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodGet, path: "/api/v1/merchant/onboarding/status", headers: merchantHeaders, status: http.StatusOK,
		}), &response)
		return response.Data
	}
	oneLive := readWizard()
	require.True(t, oneLive.PurchaseAvailable, "a paused sibling must not disable the other plan")
	require.Len(t, oneLive.PublicationReadyPlans, 1)
	require.Equal(t, extraVersion.Data.ID, oneLive.PublicationReadyPlans[0].PlanVersionID)

	alternateControlPath := "/merchant/acceptance-points/" + point.String() + "/financing-plans/" + extraPlan.Data.ID.String() + "/lifecycle"
	beforePause := observePointConfirmationEffects(t, ctx, db)
	beforePauseWrites := financialObserver.writes.Load()
	releasePause, pauseResponse := startPointConfirmationAtObservation(t, ctx, router, financialObserver, withNewCommand(otherAuth), otherPath, otherOffer.EvaluationGeneration)
	client.post(alternateControlPath, withNewCommand(merchantHeaders), map[string]any{"expected_revision": 0, "blocked": true, "reason": "Pause all plans"}, http.StatusOK)
	pauseResult := finishPointConfirmationRace(t, ctx, releasePause, pauseResponse)
	require.Equal(t, beforePause, observePointConfirmationEffects(t, ctx, db))
	require.Equal(t, beforePauseWrites, financialObserver.writes.Load())
	require.Equal(t, http.StatusConflict, pauseResult.Code, pauseResult.Body.String())
	require.Contains(t, pauseResult.Body.String(), `"code":"CONFLICT"`)
	assertValidButUnavailable := func() {
		t.Helper()
		state := readWizard()
		require.True(t, state.OnboardingComplete)
		require.EqualValues(t, 1, state.Points[0].PaymentLinks.ValidPublishedCount)
		require.Zero(t, state.Points[0].PaymentLinks.UsablePublishedCount)
		require.False(t, state.PurchaseAvailable)
		require.False(t, state.NewCommitmentAllowed)
		require.NotContains(t, state.NextActions, "issue_payment_link")
		require.NotContains(t, state.Blockers, merchantparticipationuc.StatusBlocker{Code: "POINT_PAYMENT_LINK_REQUIRED"})
		callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: base + link.Data.PublicToken, status: http.StatusConflict})
	}
	assertValidButUnavailable()
	callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: withNewCommand(otherAuth), status: http.StatusConflict, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		otherAuth,
		otherPath,
		otherOffer.EvaluationGeneration,
		http.StatusForbidden,
		cerr.CodeForbidden,
	)
	var blockedContract bool
	require.NoError(t, db.QueryRow(ctx, `SELECT contract_id IS NOT NULL FROM bnpl.checkout_sessions WHERE public_token=$1`, otherSession.Token).Scan(&blockedContract))
	require.False(t, blockedContract, "unavailable plans cannot create a new contract")

	adminControlPath := "/admin/merchant/acceptance-points/" + point.String() + "/financing-plans/" + extraPlan.Data.ID.String() + "/lifecycle"
	controlAdmin := onboardingCommand(localFakeProviderActor(permission.MerchantParticipationsManageAny))
	client.post(adminControlPath, withNewCommand(controlAdmin), map[string]any{"external_merchant_id": merchant, "expected_revision": 1, "blocked": true, "reason": "Independent admin suspension"}, http.StatusOK)
	client.post(alternateControlPath, withNewCommand(merchantHeaders), map[string]any{"expected_revision": 2, "blocked": false, "reason": "Merchant resumes only its own axis"}, http.StatusOK)
	assertValidButUnavailable()
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		otherAuth,
		otherPath,
		otherOffer.EvaluationGeneration,
		http.StatusForbidden,
		cerr.CodeForbidden,
	)
	client.post(adminControlPath, withNewCommand(controlAdmin), map[string]any{"external_merchant_id": merchant, "expected_revision": 3, "blocked": false, "reason": "Admin clears only its own axis"}, http.StatusOK)
	resumed := readWizard()
	require.True(t, resumed.PurchaseAvailable)
	require.EqualValues(t, 1, resumed.Points[0].PaymentLinks.ValidPublishedCount)
	require.EqualValues(t, 1, resumed.Points[0].PaymentLinks.UsablePublishedCount)
	var unchangedLinks int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1 AND id=$2 AND public_token=$3`, point, link.Data.LinkID, link.Data.PublicToken).Scan(&unchangedLinks))
	require.Equal(t, 1, unchangedLinks, "the same link and public token survive both control axes")
	callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: base + link.Data.PublicToken, status: http.StatusOK})
	offerReplay := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: otherPath + "/selection", auth: otherAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, extraVersion.Data.ID.String(), firstChoice.EvaluationGeneration)})
	require.Equal(t, otherOffer.EvaluationGeneration, offerReplay.EvaluationGeneration)
	otherAuth[header.IdempotencyKey] = uuid.NewString()
	alternateConfirmed := confirmFakeProviderCheckout(t, router, db, otherAuth, otherSession.Token, otherPath, otherOffer.EvaluationGeneration)
	require.True(t, alternateConfirmed.PaymentRequired)
	var alternateContract model.ContractID
	var alternateIntent string
	require.NoError(t, db.QueryRow(ctx, `SELECT c.id,p.financial_payment_intent_id FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id JOIN bnpl.payment_attempts p ON p.contract_id=c.id WHERE s.public_token=$1`, otherSession.Token).Scan(&alternateContract, &alternateIntent))
	require.NoError(t, fc.SetCheckoutOutcome(alternateIntent, checkoutpayment.SucceededPaymentStatus))
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, alternateIntent))
	alternateFinished := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: otherPath, auth: otherAuth, status: http.StatusOK})
	require.Equal(t, model.CompletedCheckoutSessionStatus, alternateFinished.Status)
	require.NotNil(t, alternateFinished.Receipt)
	require.Equal(t, alternateContract, alternateFinished.Receipt.ID)
	require.Equal(t, extraVersion.Data.ID, alternateFinished.Receipt.PlanVersionID)
	for _, evidence := range []struct {
		contract     model.ContractID
		rate, shares int
	}{{contract, 123, 1}, {alternateContract, 251, 2}} {
		var rate, shares int
		var entitlement *string
		require.NoError(t, db.QueryRow(ctx, `SELECT q.commission_rate_bps,jsonb_array_length(q.relative_schedule),c.financial_merchant_entitlement_id FROM bnpl.merchant_commission_quotes q JOIN bnpl.contracts c ON c.id=q.contract_id WHERE c.id=$1`, evidence.contract).Scan(&rate, &shares, &entitlement))
		require.Equal(t, evidence.rate, rate)
		require.Equal(t, evidence.shares, shares)
		require.NotNil(t, entitlement)
		require.NotEmpty(t, *entitlement)
	}
	// Clearing the merchant axis restores the first approved plan on this link.
	client.post(planControlPath, withNewCommand(merchantHeaders), map[string]any{"expected_revision": 1, "blocked": false, "reason": "Synthetic plan resume"}, http.StatusOK)

	// Add a Pay Next Month product to the active Point through the merchant
	// workflow, without creating another link or rewriting the Point revision.
	var monthlyPlan, monthlyVersion struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	client.decode(client.post("/admin/financing-plans", withNewCommand(adminHeaders), map[string]any{"code": "fresh_purchase_monthly", "name": "Monthly synthetic plan", "credit_kind": model.PayNextMonthCreditKind, "catalog_visible": true, "catalog_requestable": true}, http.StatusCreated), &monthlyPlan)
	monthlyPath := "/admin/financing-plans/" + monthlyPlan.Data.ID.String()
	client.decode(client.post(monthlyPath+"/versions", withNewCommand(adminHeaders), map[string]any{"installment_count": 1, "initial_payment_required": false}, http.StatusCreated), &monthlyVersion)
	monthlyVersionPath := monthlyPath + "/versions/" + monthlyVersion.Data.ID.String()
	client.post(monthlyVersionPath+"/publish", withNewCommand(adminHeaders), nil, http.StatusOK)
	client.post(monthlyVersionPath+"/activate", withNewCommand(adminHeaders), nil, http.StatusOK)
	monthlyID := model.FinancingPlanVersionID(monthlyVersion.Data.ID)
	client.post(applicationPath+"/financing-plans", withNewCommand(merchantHeaders), map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{monthlyID}}, http.StatusOK)
	monthlyIssued := advance()
	require.Equal(t, "annex_consent", monthlyIssued.WaitingFor)
	var monthlyDocument wireOnboardingDocument
	for _, doc := range monthlyIssued.Wizard.Points[0].Annexes {
		if doc.PlanVersionID != nil && *doc.PlanVersionID == monthlyID {
			monthlyDocument = doc
		}
	}
	require.False(t, monthlyDocument.ID.IsZero())
	accept("/merchant/acceptance-point-annexes/", monthlyDocument)
	monthlyReady := advance()
	require.Equal(t, revision, monthlyReady.Wizard.Points[0].LifecycleRevision)
	allocateSecondBuyerMonthlyCredit(t, ctx, app, otherBuyer, "1000000028")
	// A new independent checkout of the same second buyer uses the same public
	// token, choosing the newly accepted monthly version and separate credit.
	otherAuth[header.IdempotencyKey] = uuid.NewString()
	monthlySession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: otherAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR","description":"سفارش ماهانه"}`})
	require.NotEqual(t, otherSession.Token, monthlySession.Token)
	monthlySessionPath := base + "checkout-sessions/" + monthlySession.Token
	monthlyOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: monthlySessionPath + "/selection", auth: otherAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, monthlyID.String(), monthlySession.EvaluationGeneration)})
	require.NotNil(t, monthlyOffer.Offer)
	require.Equal(t, "approved", string(monthlyOffer.Offer.Outcome))
	require.Equal(t, model.PayNextMonthCreditKind, monthlyOffer.Offer.CreditKind)
	otherAuth[header.IdempotencyKey] = uuid.NewString()
	monthlyConfirmed := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: monthlySessionPath + "/confirm", auth: otherAuth, status: http.StatusOK, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, monthlyOffer.EvaluationGeneration)})
	require.False(t, monthlyConfirmed.PaymentRequired)
	require.Empty(t, monthlyConfirmed.RedirectURL)
	monthlyResult := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: monthlySessionPath, auth: otherAuth, status: http.StatusOK})
	require.Equal(t, model.CompletedCheckoutSessionStatus, monthlyResult.Status)
	require.NotNil(t, monthlyResult.Receipt)
	require.Equal(t, monthlyID, monthlyResult.Receipt.PlanVersionID)
	require.NotNil(t, monthlyResult.Receipt.UpfrontReceivedMinor)
	require.Zero(t, *monthlyResult.Receipt.UpfrontReceivedMinor)
	require.NotEqual(t, finished.Receipt.ID, monthlyResult.Receipt.ID)
	// A merchant matches both receipts via the existing protected sales API.
	for _, receipt := range []*wirePointPurchaseReceipt{finished.Receipt, alternateFinished.Receipt, monthlyResult.Receipt} {
		var sales struct {
			Data []struct {
				ID                   model.ContractID `json:"id"`
				CustomerID           model.CustomerID `json:"customer_id"`
				RequestedAmountMinor uint64           `json:"requested_amount_minor"`
				PointPurchase        struct {
					ReceiptID              model.ContractID             `json:"receipt_id"`
					PlanVersionID          model.FinancingPlanVersionID `json:"financing_plan_version_id"`
					UpfrontReceivedMinor   *uint64                      `json:"upfront_received_amount_minor"`
					FinancedAmountMinor    *uint64                      `json:"financed_amount_minor"`
					SettlementPayableMinor *uint64                      `json:"settlement_payable_amount_minor"`
					SettlementPlanStatus   *string                      `json:"settlement_plan_status"`
				} `json:"point_purchase"`
			} `json:"data"`
		}
		response := callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodGet, path: "/api/v1/merchant/sales?receipt_id=" + receipt.ID.String(),
			headers: merchantHeaders, status: http.StatusOK,
		})
		client.decode(response, &sales)
		require.Len(t, sales.Data, 1)
		sale := sales.Data[0]
		require.Equal(t, receipt.ID, sale.ID)
		require.Equal(t, receipt.BuyerReference, sale.CustomerID)
		require.Equal(t, receipt.RequestedAmountMinor, sale.RequestedAmountMinor)
		require.Equal(t, receipt.ID, sale.PointPurchase.ReceiptID)
		require.Equal(t, receipt.PlanVersionID, sale.PointPurchase.PlanVersionID)
		require.Equal(t, receipt.UpfrontReceivedMinor, sale.PointPurchase.UpfrontReceivedMinor)
		require.NotNil(t, sale.PointPurchase.FinancedAmountMinor)
		require.Equal(t, receipt.FinancedAmountMinor, *sale.PointPurchase.FinancedAmountMinor)
		require.NotNil(t, sale.PointPurchase.SettlementPayableMinor)
		require.NotNil(t, sale.PointPurchase.SettlementPlanStatus)
		require.NotEqual(t, "completed", *sale.PointPurchase.SettlementPlanStatus, "recognized sale does not imply payout")
	}

	var actualMonthlyVersion model.FinancingPlanVersionID
	var monthlyAttempts int
	require.NoError(t, db.QueryRow(ctx, `SELECT c.financing_plan_version_id,(SELECT count(*) FROM bnpl.payment_attempts pa WHERE pa.contract_id=c.id) FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id WHERE s.public_token=$1`, monthlySession.Token).Scan(&actualMonthlyVersion, &monthlyAttempts))
	require.Equal(t, monthlyID, actualMonthlyVersion)
	require.Zero(t, monthlyAttempts, "no-upfront purchase must not create a Payment Attempt")
	if mixed {
		// Start an independent application on a second social account only after a
		// successful sale and sales report on the first Point. No direct DB edits.
		var firstBefore string
		require.NoError(t, db.QueryRow(ctx, `SELECT jsonb_build_object(
          'point', (SELECT to_jsonb(p) FROM bnpl.merchant_acceptance_points p WHERE id=$1),
          'lifecycle', (SELECT jsonb_agg(to_jsonb(l) ORDER BY revision) FROM bnpl.merchant_acceptance_point_lifecycle l WHERE acceptance_point_id=$1),
          'annexes', (SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM bnpl.agreements a WHERE acceptance_point_id=$1),
          'links', (SELECT jsonb_agg(to_jsonb(pl) ORDER BY id) FROM bnpl.merchant_payment_links pl WHERE merchant_acceptance_point_id=$1)
        )::text`, point).Scan(&firstBefore))
		savedApplicationPath := applicationPath
		client.decode(client.post(draftPath+"?start_new=true", withNewCommand(merchantHeaders), nil, http.StatusOK), &draft)
		require.False(t, draft.Data.Sealed)
		selection, err := json.Marshal(map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-social-channel-second"})
		require.NoError(t, err)
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(merchantHeaders), body: string(selection), status: http.StatusOK}), &draft)
		client.decode(client.post(draftPath+"/seal", withNewCommand(merchantHeaders), map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}, http.StatusOK), &draft)
		require.True(t, draft.Data.Sealed)
		applicationPath = "/merchant/onboarding/applications/" + draft.Data.ID.String()
		second := advance()
		require.NotNil(t, second.Wizard.Master)
		require.Equal(t, activated.Wizard.Master.ID, second.Wizard.Master.ID)
		require.Equal(t, "plan_selection", second.WaitingFor)
		client.post(applicationPath+"/financing-plans", withNewCommand(merchantHeaders), map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{primary.PlanVersionID}}, http.StatusOK)
		second = advance()
		require.Equal(t, "annex_consent", second.WaitingFor)
		var secondPoint wireOnboardingPoint
		for _, candidate := range second.Wizard.Points {
			if candidate.Selected {
				secondPoint = candidate
			}
		}
		require.False(t, secondPoint.ID.IsZero())
		require.NotEqual(t, point, secondPoint.ID)
		require.Len(t, secondPoint.Annexes, 1)
		require.Equal(t, primary.PlanVersionID, *secondPoint.Annexes[0].PlanVersionID)
		accept("/merchant/acceptance-point-annexes/", secondPoint.Annexes[0])
		require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
		var actualStatus model.MerchantAcceptancePointStatus
		require.NoError(t, db.QueryRow(ctx, "SELECT to_status FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 ORDER BY revision DESC LIMIT 1", secondPoint.ID).Scan(&actualStatus))
		require.Equal(t, model.ActiveAcceptancePointStatus, actualStatus)
		var firstAfter string
		require.NoError(t, db.QueryRow(ctx, `SELECT jsonb_build_object(
          'point', (SELECT to_jsonb(p) FROM bnpl.merchant_acceptance_points p WHERE id=$1),
          'lifecycle', (SELECT jsonb_agg(to_jsonb(l) ORDER BY revision) FROM bnpl.merchant_acceptance_point_lifecycle l WHERE acceptance_point_id=$1),
          'annexes', (SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM bnpl.agreements a WHERE acceptance_point_id=$1),
          'links', (SELECT jsonb_agg(to_jsonb(pl) ORDER BY id) FROM bnpl.merchant_payment_links pl WHERE merchant_acceptance_point_id=$1)
        )::text`, point).Scan(&firstAfter))
		require.JSONEq(t, firstBefore, firstAfter)
		var masters, points, secondLinks, localOutlets, terminals int
		require.NoError(t, db.QueryRow(
			ctx,
			`SELECT
          (SELECT count(*) FROM bnpl.agreements WHERE agreement_type='merchant_master' AND merchant_profile_id=$1),
          (SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE merchant_profile_id=$1),
          (SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$2),
          (SELECT count(*) FROM bnpl.merchant_outlets WHERE merchant_profile_id=$1),
          (SELECT count(*) FROM bnpl.merchant_terminals WHERE external_merchant_id=$3)`,
			profile,
			secondPoint.ID,
			merchant,
		).Scan(
			&masters,
			&points,
			&secondLinks,
			&localOutlets,
			&terminals,
		))
		require.Equal(t, 1, masters)
		require.Equal(t, 2, points)
		require.Zero(t, secondLinks+localOutlets+terminals)
		applicationPath = savedApplicationPath
		// The following first-Point checkout calls prove the prior link still works.
	}

	// Revoke an actual exact eligibility and terminate an unrelated governing
	// Annex after the customer obtained Offers. Neither action may create a
	// new financial record or invalidate the healthy primary plan.
	eligibilityAuth := withNewCommand(auth)
	eligibilitySession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: eligibilityAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	eligibilityPath := base + "checkout-sessions/" + eligibilitySession.Token
	eligibilityOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: eligibilityPath + "/selection", auth: eligibilityAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, extraVersion.Data.ID.String(), eligibilitySession.EvaluationGeneration)})
	require.NotNil(t, eligibilityOffer.Offer)
	require.Equal(t, "approved", string(eligibilityOffer.Offer.Outcome))
	eligibilityAdmin := onboardingCommand(localFakeProviderActor(permission.MerchantFinancingEligibilitiesManageAny, permission.MerchantPurchaseChannelEligibilitiesManageAny))
	client.post("/admin/merchant/onboarding/acceptance-points/eligibility", withNewCommand(eligibilityAdmin), map[string]any{"external_merchant_id": merchant, "acceptance_point_id": point, "financing_plan_id": extraPlan.Data.ID, "financing_plan_version_id": extraVersion.Data.ID, "status": "revoked"}, http.StatusOK)
	assertPointConfirmationBlocked(t, ctx, router, db, financialObserver, eligibilityAuth, eligibilityPath, eligibilityOffer.EvaluationGeneration, http.StatusForbidden, cerr.CodeForbidden)

	annexAuth := withNewCommand(otherAuth)
	annexSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: annexAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	annexPath := base + "checkout-sessions/" + annexSession.Token
	annexOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: annexPath + "/selection", auth: annexAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, monthlyID.String(), annexSession.EvaluationGeneration)})
	require.NotNil(t, annexOffer.Offer)
	require.Equal(t, "approved", string(annexOffer.Offer.Outcome))
	client.post("/admin/agreements/"+monthlyDocument.ID.String()+"/terminate", withNewCommand(adminHeaders), map[string]any{"command_id": uuid.NewString()}, http.StatusOK)
	var terminated model.AgreementStatus
	require.NoError(t, db.QueryRow(ctx, `SELECT status FROM bnpl.agreements WHERE id=$1`, monthlyDocument.ID).Scan(&terminated))
	require.Equal(t, model.TerminatedAgreementStatus, terminated)
	assertPointConfirmationBlocked(t, ctx, router, db, financialObserver, annexAuth, annexPath, annexOffer.EvaluationGeneration, http.StatusForbidden, cerr.CodeForbidden)

	// Keep an uncommitted buyer offer on the live Point before suspending it.
	suspendAuth := withNewCommand(auth)
	suspendSession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: suspendAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	suspendPath := base + "checkout-sessions/" + suspendSession.Token
	suspendOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: suspendPath + "/selection", auth: suspendAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), suspendSession.EvaluationGeneration)})
	require.NotNil(t, suspendOffer.Offer)
	require.Equal(t, "approved", string(suspendOffer.Offer.Outcome))
	// A different owner acquires a legitimate claim before the Point is
	// suspended. A later exact replay and provider result must still be
	// processed, without authorizing a second attempt at the suspended Point.
	recoveryAuth := withNewCommand(otherAuth)
	recoverySession := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions", auth: recoveryAuth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	recoveryPath := base + "checkout-sessions/" + recoverySession.Token
	recoveryOffer := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: recoveryPath + "/selection", auth: recoveryAuth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, primary.PlanVersionID.String(), recoverySession.EvaluationGeneration)})
	require.NotNil(t, recoveryOffer.Offer)
	require.Equal(t, "approved", string(recoveryOffer.Offer.Outcome))
	recoveryAuth = withNewCommand(recoveryAuth)
	recoveryConfirmed := confirmFakeProviderCheckout(t, router, db, recoveryAuth, recoverySession.Token, recoveryPath, recoveryOffer.EvaluationGeneration)
	require.True(t, recoveryConfirmed.PaymentRequired)
	require.NotEmpty(t, recoveryConfirmed.RedirectURL)
	var recoveringContract model.ContractID
	var recoveringIntent string
	require.NoError(t, db.QueryRow(ctx, `SELECT c.id,p.financial_payment_intent_id FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id JOIN bnpl.payment_attempts p ON p.contract_id=c.id WHERE s.public_token=$1`, recoverySession.Token).Scan(&recoveringContract, &recoveringIntent))
	// Suspending the shared point cannot cancel already recognized financing.
	client.post("/merchant/acceptance-points/"+point.String()+"/lifecycle", withNewCommand(merchantHeaders), map[string]any{"expected_revision": revision, "status": "suspended", "reason": "Synthetic post-purchase lifecycle check"}, http.StatusOK)
	var afterStatus model.ContractStatus
	var afterEntitlement *string
	require.NoError(t, db.QueryRow(ctx, `SELECT status, financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1`, contract).Scan(&afterStatus, &afterEntitlement))
	require.Equal(t, contractStatus, afterStatus)
	require.Equal(t, entitlement, afterEntitlement)
	assertPointConfirmationBlocked(
		t,
		ctx,
		router,
		db,
		financialObserver,
		suspendAuth,
		suspendPath,
		suspendOffer.EvaluationGeneration,
		http.StatusForbidden,
		cerr.CodeForbidden,
	)
	recoveryBefore := observePointConfirmationEffects(t, ctx, db)
	recoveryWrites := financialObserver.writes.Load()
	recoveryReplay := confirmFakeProviderCheckout(t, router, db, recoveryAuth, recoverySession.Token, recoveryPath, recoveryOffer.EvaluationGeneration)
	require.True(t, recoveryReplay.PaymentRequired)
	require.Equal(t, recoveryConfirmed.RedirectURL, recoveryReplay.RedirectURL)
	require.Equal(t, recoveryBefore, observePointConfirmationEffects(t, ctx, db))
	require.Equal(t, recoveryWrites, financialObserver.writes.Load())
	require.NoError(t, fc.SetCheckoutOutcome(recoveringIntent, checkoutpayment.SucceededPaymentStatus))
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, recoveringIntent))
	recovered := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: recoveryPath, auth: recoveryAuth, status: http.StatusOK})
	require.Equal(t, model.CompletedCheckoutSessionStatus, recovered.Status)
	require.NotNil(t, recovered.Receipt)
	require.Equal(t, recoveringContract, recovered.Receipt.ID)
	var recoveredAttempts int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, recoveringContract).Scan(&recoveredAttempts))
	require.Equal(t, 1, recoveredAttempts, "recovery must not originate a new attempt")

	// Collect the actual no-prepayment monthly debt through the same
	// production resolver and REST API after all purchase assertions.
	collectRecognizedInstallments(t, fakeProviderCheckoutFixture{
		ctx: ctx, app: app, db: db, fc: fc, engine: router, auth: otherAuth,
		contractID: monthlyResult.Receipt.ID,
	}, model.PayNextMonthCreditKind, 1)
}
